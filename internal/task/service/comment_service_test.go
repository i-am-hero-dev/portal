package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// mockCommentStorage implements task.CommentStorage for unit tests.
type mockCommentStorage struct {
	createFn     func(ctx context.Context, c *taskmodel.Comment) error
	findByTaskFn func(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	findByIDFn   func(ctx context.Context, id bson.ObjectID) (*taskmodel.Comment, error)
	softDeleteFn func(ctx context.Context, id bson.ObjectID) error
	ensureIdxFn  func(ctx context.Context) error
}

func (m *mockCommentStorage) Create(ctx context.Context, c *taskmodel.Comment) error {
	return m.createFn(ctx, c)
}

func (m *mockCommentStorage) FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error) {
	return m.findByTaskFn(ctx, taskID)
}

func (m *mockCommentStorage) CountNotByUserSince(context.Context, bson.ObjectID, time.Time) (int, error) {
	return 0, nil
}

func (m *mockCommentStorage) FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Comment, error) {
	return m.findByIDFn(ctx, id)
}

func (m *mockCommentStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	return m.softDeleteFn(ctx, id)
}

func (m *mockCommentStorage) MoveToTask(_ context.Context, _, _ bson.ObjectID, _ string) (int64, error) {
	return 0, nil
}

func (m *mockCommentStorage) EnsureIndexes(ctx context.Context) error {
	if m.ensureIdxFn != nil {
		return m.ensureIdxFn(ctx)
	}
	return nil
}

func commentTestCtx() context.Context {
	return tenant.Set(context.Background(), "tenant-1")
}

func newCommentTestService(t *testing.T, cs *mockCommentStorage, ts task.Storage) (*CommentServiceImpl, *mockPublisher) {
	t.Helper()
	pub := &mockPublisher{}
	svc, err := NewCommentService(CommentConfig{
		Storage:     cs,
		TaskStorage: ts,
		Publisher:   pub,
		Logger:      zap.NewNop(),
	})
	require.NoError(t, err)
	return svc, pub
}

func TestCommentService_Create_Success(t *testing.T) {
	taskOID := bson.NewObjectID()
	ts := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == taskOID {
				return &taskmodel.Task{ID: taskOID}, nil
			}
			return nil, task.ErrTaskNotFound
		},
	}
	cs := &mockCommentStorage{
		createFn: func(_ context.Context, c *taskmodel.Comment) error {
			c.ID = bson.NewObjectID()
			return nil
		},
	}

	svc, pub := newCommentTestService(t, cs, ts)
	ctx := commentTestCtx()

	comment, err := svc.Create(ctx, taskOID.Hex(), "Hello world")
	require.NoError(t, err)
	require.NotNil(t, comment)
	require.Equal(t, "Hello world", comment.Body)
	require.Equal(t, taskOID, comment.TaskID)
	require.Equal(t, "tenant-1", comment.TenantID)
	require.Len(t, pub.published, 1)
	require.Equal(t, "task.comment.created", pub.published[0].EventType)
}

func TestCommentService_Create_EmptyBody(t *testing.T) {
	svc, _ := newCommentTestService(t, &mockCommentStorage{}, &mockStorage{})
	ctx := commentTestCtx()

	_, err := svc.Create(ctx, bson.NewObjectID().Hex(), "   ")
	require.ErrorIs(t, err, task.ErrCommentBodyRequired)
}

func TestCommentService_Create_BodyTooLong(t *testing.T) {
	svc, _ := newCommentTestService(t, &mockCommentStorage{}, &mockStorage{})
	ctx := commentTestCtx()

	longBody := strings.Repeat("a", taskmodel.MaxCommentBodyLength+1)
	_, err := svc.Create(ctx, bson.NewObjectID().Hex(), longBody)
	require.ErrorIs(t, err, task.ErrCommentBodyTooLong)
}

func TestCommentService_Create_TaskNotFound(t *testing.T) {
	ts := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}
	cs := &mockCommentStorage{}
	svc, _ := newCommentTestService(t, cs, ts)
	ctx := commentTestCtx()

	_, err := svc.Create(ctx, bson.NewObjectID().Hex(), "Hello")
	require.Error(t, err)
}

func TestCommentService_ListByTask_Chronological(t *testing.T) {
	taskOID := bson.NewObjectID()
	cs := &mockCommentStorage{
		findByTaskFn: func(_ context.Context, id bson.ObjectID) ([]*taskmodel.Comment, error) {
			require.Equal(t, taskOID, id)
			return []*taskmodel.Comment{
				{Body: "First"},
				{Body: "Second"},
			}, nil
		},
	}
	svc, _ := newCommentTestService(t, cs, &mockStorage{})
	ctx := commentTestCtx()

	comments, err := svc.ListByTask(ctx, taskOID.Hex())
	require.NoError(t, err)
	require.Len(t, comments, 2)
	require.Equal(t, "First", comments[0].Body)
}

func TestCommentService_Delete_Success(t *testing.T) {
	commentOID := bson.NewObjectID()
	taskOID := bson.NewObjectID()
	cs := &mockCommentStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Comment, error) {
			return &taskmodel.Comment{ID: commentOID, TaskID: taskOID, AuthorID: "user-1"}, nil
		},
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error {
			require.Equal(t, commentOID, id)
			return nil
		},
	}
	svc, pub := newCommentTestService(t, cs, &mockStorage{})
	ctx := commentTestCtx()

	err := svc.Delete(ctx, commentOID.Hex())
	require.NoError(t, err)
	require.Len(t, pub.published, 1)
	require.Equal(t, "task.comment.deleted", pub.published[0].EventType)
}

func TestCommentService_Delete_NotFound(t *testing.T) {
	cs := &mockCommentStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Comment, error) {
			return nil, task.ErrCommentNotFound
		},
	}
	svc, _ := newCommentTestService(t, cs, &mockStorage{})
	ctx := commentTestCtx()

	err := svc.Delete(ctx, bson.NewObjectID().Hex())
	require.ErrorIs(t, err, task.ErrCommentNotFound)
}

// Verify that mockPublisher captures events correctly (reused from mock_test.go).
var (
	_ = (*mockPublisher)(nil)
	_ = (*model.Event)(nil)
)

func (m *mockCommentStorage) SetReviewSHA(context.Context, bson.ObjectID, string) error { return nil }
func (m *mockCommentStorage) SetReviewLate(context.Context, bson.ObjectID) error        { return nil }
func (m *mockCommentStorage) SetReviewTakesBack(context.Context, bson.ObjectID, string) error {
	return nil
}
func (m *mockCommentStorage) SetReviewFiled(context.Context, bson.ObjectID, string, string) error {
	return nil
}
