package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestDetectStale_FindsInProgressOver7Days(t *testing.T) {
	tenDaysAgo := utc.Now().Add(-10 * 24 * time.Hour)
	taskStorage := &mockStaleTaskStorage{
		findStaleByStatusFn: func(_ context.Context, _ bson.ObjectID, status string, _ time.Time) ([]*taskmodel.Task, error) {
			if status == taskmodel.StatusInProgress {
				return []*taskmodel.Task{{
					ID: bson.NewObjectID(), Key: "TEST-1", Title: "Stale task",
					Status: taskmodel.StatusInProgress, LastStatusChangeAt: &tenDaysAgo,
					UpdatedAt: tenDaysAgo,
				}}, nil
			}
			return nil, nil
		},
		markStaleFn: func(_ context.Context, _ bson.ObjectID, _ time.Time, days int) error {
			assert.Equal(t, 10, days)
			return nil
		},
	}

	svc, _, pub := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})

	result, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	assert.Len(t, result.StaleTasks, 1)
	assert.Equal(t, "TEST-1", result.StaleTasks[0].TaskKey)
	assert.Len(t, pub.events, 1) // event published
}

func TestDetectStale_FindsTodoOver14Days(t *testing.T) {
	twentyDaysAgo := utc.Now().Add(-20 * 24 * time.Hour)
	taskStorage := &mockStaleTaskStorage{
		findStaleByStatusFn: func(_ context.Context, _ bson.ObjectID, status string, _ time.Time) ([]*taskmodel.Task, error) {
			if status == taskmodel.StatusTodo {
				return []*taskmodel.Task{{
					ID: bson.NewObjectID(), Key: "TEST-2", Status: taskmodel.StatusTodo,
					LastStatusChangeAt: &twentyDaysAgo, UpdatedAt: twentyDaysAgo,
				}}, nil
			}
			return nil, nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	result, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	assert.Len(t, result.StaleTasks, 1)
}

func TestDetectStale_IgnoresDoneTasks(t *testing.T) {
	taskStorage := &mockStaleTaskStorage{
		findStaleByStatusFn: func(_ context.Context, _ bson.ObjectID, status string, _ time.Time) ([]*taskmodel.Task, error) {
			// Done status should never be queried (threshold=0).
			assert.NotEqual(t, taskmodel.StatusDone, status)
			return nil, nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	result, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	assert.Empty(t, result.StaleTasks)
}

func TestDetectStale_SkipsRecentlyUpdatedTasks(t *testing.T) {
	tenDaysAgo := utc.Now().Add(-10 * 24 * time.Hour)
	taskStorage := &mockStaleTaskStorage{
		findStaleByStatusFn: func(_ context.Context, _ bson.ObjectID, _ string, _ time.Time) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{{
				ID: bson.NewObjectID(), Key: "TEST-3", Status: taskmodel.StatusInProgress,
				LastStatusChangeAt: &tenDaysAgo,
				UpdatedAt:          utc.Now(), // recently updated
			}}, nil
		},
	}

	svc, _, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	result, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	assert.Empty(t, result.StaleTasks) // skipped due to recent activity
}

func TestDetectStale_PublishesEvent_WhenStaleFound(t *testing.T) {
	tenDaysAgo := utc.Now().Add(-10 * 24 * time.Hour)
	taskStorage := &mockStaleTaskStorage{
		findStaleByStatusFn: func(_ context.Context, _ bson.ObjectID, status string, _ time.Time) ([]*taskmodel.Task, error) {
			if status == taskmodel.StatusInProgress {
				return []*taskmodel.Task{{
					ID: bson.NewObjectID(), Key: "TEST-4", Status: taskmodel.StatusInProgress,
					LastStatusChangeAt: &tenDaysAgo, UpdatedAt: tenDaysAgo,
				}}, nil
			}
			return nil, nil
		},
	}

	svc, _, pub := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})
	_, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	require.Len(t, pub.events, 1)
	assert.Equal(t, "agent.stale.detected", pub.events[0].EventType)
}

func TestDetectStale_NoEvent_WhenNoStale(t *testing.T) {
	taskStorage := &mockStaleTaskStorage{}
	svc, _, pub := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})

	_, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	assert.Empty(t, pub.events)
}

func TestDetectStale_RecordsAgentAction(t *testing.T) {
	taskStorage := &mockStaleTaskStorage{}
	svc, actionSvc, _ := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})

	_, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	require.Len(t, actionSvc.started, 1)
	assert.Equal(t, model.ActionStaleDetection, actionSvc.started[0].ActionType)
	require.Len(t, actionSvc.completed, 1)
}

func TestDetectStale_EmptyProject_ReturnsEmptyResult(t *testing.T) {
	taskStorage := &mockStaleTaskStorage{}
	svc, _, pub := newTestStaleSvc(taskStorage, &mockStaleProjectStorage{})

	result, err := svc.DetectStale(context.Background(), "tenant-1", bson.NewObjectID().Hex())
	require.NoError(t, err)
	assert.Empty(t, result.StaleTasks)
	assert.Empty(t, pub.events)
}

// An empty tenant must not reach the task storage unscoped (HERO-264).
func TestDetectStale_EmptyTenant_Rejected(t *testing.T) {
	svc, _, _ := newTestStaleSvc(&mockStaleTaskStorage{}, &mockStaleProjectStorage{})
	_, err := svc.DetectStale(context.Background(), "", bson.NewObjectID().Hex())
	require.Error(t, err)
}
