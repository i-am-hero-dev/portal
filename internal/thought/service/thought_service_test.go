package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/thought"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/tenant"
)

const testTenantID = "tenant-1"

func ctxWithTenant() context.Context {
	return tenant.Set(context.Background(), testTenantID)
}

func newTestService(t *testing.T) (*ThoughtService, *thoughtmocks.Storage, *eventmocks.Publisher) {
	t.Helper()
	storage := thoughtmocks.NewStorage(t)
	publisher := eventmocks.NewPublisher(t)
	svc, err := New(Config{
		Storage:   storage,
		Publisher: publisher,
		Logger:    zap.NewNop(),
	})
	require.NoError(t, err)
	return svc, storage, publisher
}

func TestThoughtService_Create_Success(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := ctxWithTenant()

	projectID := bson.NewObjectID()
	storage.EXPECT().Create(ctx, mock.AnythingOfType("*model.Thought")).
		Run(func(_ context.Context, th *model.Thought) {
			th.ID = bson.NewObjectID()
		}).
		Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.Create(ctx, &thought.CreateInput{
		ProjectID: projectID.Hex(),
		Content:   "An interesting idea",
		Source:    model.SourceWeb,
		Tags:      []string{"feature"},
	})
	require.NoError(t, err)
	require.Equal(t, model.StatusRaw, result.Status)
	require.Equal(t, model.SourceWeb, result.Source)
	require.Equal(t, "An interesting idea", result.Content)
	require.Equal(t, testTenantID, result.TenantID)
}

func TestThoughtService_Create_EmptyContent(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	_, err := svc.Create(ctx, &thought.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Content:   "  ",
		Source:    model.SourceWeb,
	})
	require.ErrorIs(t, err, thought.ErrContentRequired)
}

func TestThoughtService_Create_InvalidSource(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	_, err := svc.Create(ctx, &thought.CreateInput{
		ProjectID: bson.NewObjectID().Hex(),
		Content:   "Some idea",
		Source:    "invalid",
	})
	require.ErrorIs(t, err, thought.ErrInvalidSource)
}

func TestThoughtService_UpdateStatus_ValidTransition(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := ctxWithTenant()

	existingID := bson.NewObjectID()
	existing := &model.Thought{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusRaw,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)
	storage.EXPECT().Update(ctx, mock.AnythingOfType("*model.Thought")).Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.UpdateStatus(ctx, existingID.Hex(), model.StatusSprouting)
	require.NoError(t, err)
	require.Equal(t, model.StatusSprouting, result.Status)
}

func TestThoughtService_UpdateStatus_InvalidTransition(t *testing.T) {
	svc, storage, _ := newTestService(t)
	ctx := ctxWithTenant()

	existingID := bson.NewObjectID()
	existing := &model.Thought{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusCrystallized,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)

	_, err := svc.UpdateStatus(ctx, existingID.Hex(), model.StatusRaw)
	require.ErrorIs(t, err, thought.ErrInvalidTransition)
}

func TestThoughtService_CrystallizeToTask_Success(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := ctxWithTenant()

	existingID := bson.NewObjectID()
	existing := &model.Thought{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusSprouting,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)
	storage.EXPECT().Update(ctx, mock.AnythingOfType("*model.Thought")).Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.CrystallizeToTask(ctx, existingID.Hex(), "HERO-42")
	require.NoError(t, err)
	require.Equal(t, model.StatusCrystallized, result.Status)
	require.Equal(t, "HERO-42", result.CrystallizedTaskID)
}

func TestThoughtService_CrystallizeToTask_AlreadyCrystallized(t *testing.T) {
	svc, storage, _ := newTestService(t)
	ctx := ctxWithTenant()

	existingID := bson.NewObjectID()
	existing := &model.Thought{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusCrystallized,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)

	_, err := svc.CrystallizeToTask(ctx, existingID.Hex(), "HERO-42")
	require.ErrorIs(t, err, thought.ErrAlreadyCrystallized)
}

func TestThoughtService_CrystallizeToTask_EmptyTaskKey(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	_, err := svc.CrystallizeToTask(ctx, bson.NewObjectID().Hex(), "")
	require.ErrorIs(t, err, thought.ErrTaskKeyRequired)
}

func TestThoughtService_GetByID_InvalidID(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	_, err := svc.GetByID(ctx, "not-a-hex")
	require.ErrorIs(t, err, thought.ErrInvalidID)
}

func TestThoughtService_GetByID_NotFound(t *testing.T) {
	svc, storage, _ := newTestService(t)
	ctx := ctxWithTenant()

	oid := bson.NewObjectID()
	storage.EXPECT().FindByID(ctx, oid).Return(nil, thought.ErrThoughtNotFound)

	_, err := svc.GetByID(ctx, oid.Hex())
	require.ErrorIs(t, err, thought.ErrThoughtNotFound)
}

func TestThoughtService_ListByProject_InvalidProjectID(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	_, err := svc.ListByProject(ctx, "bad-id")
	require.ErrorIs(t, err, thought.ErrInvalidProjectID)
}

func TestThoughtService_Delete_Success(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := ctxWithTenant()

	oid := bson.NewObjectID()
	storage.EXPECT().SoftDelete(ctx, oid).Return(nil)
	// The inbox badge of open pages follows this event.
	publisher.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(e *eventmodel.Event) bool {
		return e.EventType == "thought.deleted" && e.TenantID == testTenantID
	})).Return(nil)

	err := svc.Delete(ctx, oid.Hex())
	require.NoError(t, err)
}

func TestThoughtService_Delete_InvalidID(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	err := svc.Delete(ctx, "bad-hex")
	require.ErrorIs(t, err, thought.ErrInvalidID)
}

func TestThoughtService_Create_InvalidProjectID(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := ctxWithTenant()

	_, err := svc.Create(ctx, &thought.CreateInput{
		ProjectID: "not-valid",
		Content:   "An idea",
		Source:    model.SourceWeb,
	})
	require.ErrorIs(t, err, thought.ErrInvalidProjectID)
}

func TestNew_ValidatesConfig(t *testing.T) {
	_, err := New(Config{Storage: nil, Publisher: nil, Logger: nil})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Storage is required")
}
