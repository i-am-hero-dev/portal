//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/orchestrator/model"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
)

func TestReturnBacks_TwoSweepsWakeOnce(t *testing.T) {
	s := newHand(t)
	at := s.now.Truncate(time.Millisecond).Add(-time.Hour)
	k := s.put("DEMO-41", taskmodel.StatusReview, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ActorType: "agent", ChangedAt: at}}
	})
	s.verdict(k, taskmodel.ReviewBack, firstCommit, at.Add(-time.Minute))
	tasks := taskstore.NewMongoStorage(s.ses, zap.NewNop())
	published := eventmocks.NewPublisher(t)
	published.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	svc, err := tasksvc.New(tasksvc.Config{Storage: tasks, ProjectStorage: projectstore.NewMongoStorage(s.ses, zap.NewNop()),
		Publisher: published, AuditService: audit.NewNoOpService(), Logger: zap.NewNop()})
	require.NoError(t, err)
	sweep := &task.ReturnBacks{
		InReview: func(context.Context) ([]*taskmodel.Task, error) {
			found, err := tasks.FindByID(s.ctx, k.ID)
			return []*taskmodel.Task{found}, err
		},
		Returned: tasks.FindReturnedAnywhere(task.ReturnActorID),
		Tasks:    svc,
		Gate: task.BackGate{Comments: task.CommentsOf(taskstore.NewCommentMongoStorage(s.ses, zap.NewNop())),
			History: task.HistoryOf(taskstore.NewDescriptionHistoryMongoStorage(s.ses))},
	}

	require.NoError(t, sweep.Run(t.Context()))
	require.NoError(t, sweep.Run(t.Context()))

	stored, err := tasks.FindByID(s.ctx, k.ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, stored.Status)
	assert.Len(t, s.coreKind(coreQuery{since: at.Add(time.Minute), until: s.now.Add(time.Minute)}, model.EventBack), 1)
}
