package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestService_AddReference_Success(t *testing.T) {
	taskOID := bson.NewObjectID()
	ms := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: taskOID, TenantID: "tenant-1"}, nil
		},
		addReferenceFn: func(_ context.Context, _ bson.ObjectID, _ *taskmodel.Reference) error {
			return nil
		},
	}
	svc, pub := newTestService(t, ms, &mockProjectStorage{})

	ref, err := svc.AddReference(testCtx(), taskOID.Hex(), "https://github.com/owner/repo/issues/42", "Issue link")
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/owner/repo/issues/42", ref.URL)
	assert.Equal(t, "Issue link", ref.Label)
	assert.Equal(t, taskmodel.SourceGitHubIssue, ref.SourceType)
	assert.Equal(t, "owner/repo#42", ref.ExtractedKey)
	assert.Len(t, pub.published, 1)
	assert.Equal(t, "task.reference.added", pub.published[0].EventType)
}

func TestService_AddReference_EmptyURL(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})

	_, err := svc.AddReference(testCtx(), bson.NewObjectID().Hex(), "", "label")
	require.ErrorIs(t, err, taskmodel.ErrReferenceURLRequired)
}

func TestService_AddReference_InvalidURL(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})

	_, err := svc.AddReference(testCtx(), bson.NewObjectID().Hex(), "http://not-https.com", "label")
	require.ErrorIs(t, err, taskmodel.ErrReferenceURLInvalid)
}

func TestService_AddReference_DuplicateURL(t *testing.T) {
	taskOID := bson.NewObjectID()
	existingURL := "https://github.com/owner/repo/issues/1"
	ms := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{
				ID:       taskOID,
				TenantID: "tenant-1",
				References: []taskmodel.Reference{
					{URL: existingURL},
				},
			}, nil
		},
	}
	svc, _ := newTestService(t, ms, &mockProjectStorage{})

	_, err := svc.AddReference(testCtx(), taskOID.Hex(), existingURL, "dup")
	require.ErrorIs(t, err, taskmodel.ErrReferenceDuplicate)
}

func TestService_AddReference_TaskNotFound(t *testing.T) {
	ms := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}
	svc, _ := newTestService(t, ms, &mockProjectStorage{})

	_, err := svc.AddReference(testCtx(), bson.NewObjectID().Hex(), "https://example.com", "label")
	require.Error(t, err)
}

func TestService_AddReference_AutoDetectsJira(t *testing.T) {
	taskOID := bson.NewObjectID()
	ms := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: taskOID, TenantID: "tenant-1"}, nil
		},
		addReferenceFn: func(_ context.Context, _ bson.ObjectID, _ *taskmodel.Reference) error {
			return nil
		},
	}
	svc, _ := newTestService(t, ms, &mockProjectStorage{})

	ref, err := svc.AddReference(testCtx(), taskOID.Hex(), "https://myteam.atlassian.net/browse/PROJ-99", "Jira ticket")
	require.NoError(t, err)
	assert.Equal(t, taskmodel.SourceJira, ref.SourceType)
	assert.Equal(t, "PROJ-99", ref.ExtractedKey)
}

func TestService_RemoveReference_Success(t *testing.T) {
	taskOID := bson.NewObjectID()
	ms := &mockStorage{
		removeReferenceFn: func(_ context.Context, _ bson.ObjectID, _ string) error {
			return nil
		},
	}
	svc, pub := newTestService(t, ms, &mockProjectStorage{})

	err := svc.RemoveReference(testCtx(), taskOID.Hex(), "https://example.com")
	require.NoError(t, err)
	assert.Len(t, pub.published, 1)
	assert.Equal(t, "task.reference.removed", pub.published[0].EventType)
}

func TestService_RemoveReference_TaskNotFound(t *testing.T) {
	ms := &mockStorage{
		removeReferenceFn: func(_ context.Context, _ bson.ObjectID, _ string) error {
			return task.ErrTaskNotFound
		},
	}
	svc, _ := newTestService(t, ms, &mockProjectStorage{})

	err := svc.RemoveReference(testCtx(), bson.NewObjectID().Hex(), "https://example.com")
	require.Error(t, err)
}

func TestService_AddReference_LabelTooLong(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})

	longLabel := strings.Repeat("a", taskmodel.MaxReferenceLabelLength+1)
	_, err := svc.AddReference(testCtx(), bson.NewObjectID().Hex(), "https://example.com", longLabel)
	require.ErrorIs(t, err, taskmodel.ErrReferenceLabelTooLong)
}

func TestService_RemoveReference_InvalidID(t *testing.T) {
	svc, _ := newTestService(t, &mockStorage{}, &mockProjectStorage{})

	err := svc.RemoveReference(testCtx(), "not-valid-hex", "https://example.com")
	require.ErrorIs(t, err, task.ErrTaskNotFound)
}
