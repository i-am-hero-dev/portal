package service_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/service"
	"iamhero.dev/pkg/tenant"
)

// mockStorage is a manual mock for project.Storage.
type mockStorage struct {
	createFn       func(ctx context.Context, p *model.Project) error
	findByIDFn     func(ctx context.Context, id bson.ObjectID) (*model.Project, error)
	findByTenantFn func(ctx context.Context) ([]*model.Project, error)
	updateFn       func(ctx context.Context, p *model.Project) error
	softDeleteFn   func(ctx context.Context, id bson.ObjectID) error
	usedKeys       map[string]bool
}

func (m *mockStorage) Create(ctx context.Context, p *model.Project) error {
	if m.createFn != nil {
		return m.createFn(ctx, p)
	}
	p.ID = bson.NewObjectID()
	return nil
}

func (m *mockStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.Project, error) {
	if m.findByIDFn != nil {
		return m.findByIDFn(ctx, id)
	}
	return &model.Project{ID: id, TenantID: "test-tenant", Name: "Test"}, nil
}

func (m *mockStorage) FindByTenant(ctx context.Context) ([]*model.Project, error) {
	if m.findByTenantFn != nil {
		return m.findByTenantFn(ctx)
	}
	return nil, nil
}

func (m *mockStorage) Update(ctx context.Context, _, p *model.Project) error {
	if m.updateFn != nil {
		return m.updateFn(ctx, p)
	}
	return nil
}

func (m *mockStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	if m.softDeleteFn != nil {
		return m.softDeleteFn(ctx, id)
	}
	return nil
}

func (m *mockStorage) CountByTenant(_ context.Context) (int64, error) { return 0, nil }

func (m *mockStorage) EnsureIndexes(_ context.Context) error { return nil }
func (m *mockStorage) UsedKeys(context.Context, []string) (map[string]bool, error) {
	return m.usedKeys, nil
}

func (m *mockStorage) ListAllProjects(_ context.Context) ([]*model.Project, error) {
	return nil, nil
}

// mockPublisher is a manual mock for event.Publisher.
type mockPublisher struct {
	published []*eventmodel.Event
}

func (m *mockPublisher) Publish(_ context.Context, evt *eventmodel.Event) error {
	m.published = append(m.published, evt)
	return nil
}
func (m *mockPublisher) Close() error { return nil }

var _ event.Publisher = (*mockPublisher)(nil)

// mockBillingChecker is a manual mock for project.BillingChecker.
type mockBillingChecker struct {
	checkFn func(ctx context.Context) error
}

func (m *mockBillingChecker) CheckProjectLimit(ctx context.Context) error {
	if m.checkFn != nil {
		return m.checkFn(ctx)
	}
	return nil
}

var _ project.BillingChecker = (*mockBillingChecker)(nil)

func newTestService(t *testing.T, store project.Storage, pub event.Publisher) *service.ProjectService {
	t.Helper()
	svc, err := service.New(service.Config{
		Storage:        store,
		Logger:         zap.NewNop(),
		Publisher:      pub,
		BillingChecker: &mockBillingChecker{},
	})
	require.NoError(t, err)
	return svc
}

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func TestService_Create_ValidatesName(t *testing.T) {
	tests := []struct {
		name    string
		input   *project.CreateInput
		wantErr error
	}{
		{
			name:    "empty name",
			input:   &project.CreateInput{Name: ""},
			wantErr: project.ErrProjectNameRequired,
		},
		{
			name:    "whitespace only name",
			input:   &project.CreateInput{Name: "   "},
			wantErr: project.ErrProjectNameRequired,
		},
		{
			name:    "name too long",
			input:   &project.CreateInput{Name: strings.Repeat("a", 101)},
			wantErr: project.ErrProjectNameTooLong,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, &mockStorage{}, &mockPublisher{})
			ctx := tenantCtx("test-tenant")

			_, err := svc.Create(ctx, tt.input)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestService_Create_SetsTenantID(t *testing.T) {
	store := &mockStorage{}
	pub := &mockPublisher{}
	svc := newTestService(t, store, pub)
	ctx := tenantCtx("my-tenant")

	var captured *model.Project
	store.createFn = func(_ context.Context, p *model.Project) error {
		captured = p
		p.ID = bson.NewObjectID()
		return nil
	}

	result, err := svc.Create(ctx, &project.CreateInput{Name: "My Project"})
	require.NoError(t, err)
	assert.Equal(t, "my-tenant", captured.TenantID)
	assert.Equal(t, "My Project", result.Name)
}

func TestService_Create_PublishesEvent(t *testing.T) {
	pub := &mockPublisher{}
	svc := newTestService(t, &mockStorage{}, pub)
	ctx := tenantCtx("event-tenant")

	_, err := svc.Create(ctx, &project.CreateInput{Name: "Evented"})
	require.NoError(t, err)
	require.Len(t, pub.published, 1)
	assert.Equal(t, "project.created", pub.published[0].EventType)
	assert.Equal(t, "event-tenant", pub.published[0].TenantID)
}

func TestService_GetByID_InvalidID(t *testing.T) {
	svc := newTestService(t, &mockStorage{}, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	_, err := svc.GetByID(ctx, "not-a-valid-id")
	require.ErrorIs(t, err, project.ErrProjectNotFound)
}

func TestService_Update_ChangesFields(t *testing.T) {
	store := &mockStorage{}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	oid := bson.NewObjectID()
	store.findByIDFn = func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
		return &model.Project{ID: id, TenantID: "test-tenant", Name: "Old"}, nil
	}

	var updated *model.Project
	store.updateFn = func(_ context.Context, p *model.Project) error {
		updated = p
		return nil
	}

	newName := "New Name"
	result, err := svc.Update(ctx, oid.Hex(), &project.UpdateInput{Name: &newName})
	require.NoError(t, err)
	assert.Equal(t, "New Name", result.Name)
	assert.Equal(t, "New Name", updated.Name)
}

func TestService_Delete_CallsSoftDelete(t *testing.T) {
	store := &mockStorage{}
	pub := &mockPublisher{}
	svc := newTestService(t, store, pub)
	ctx := tenantCtx("test-tenant")

	oid := bson.NewObjectID()
	var deletedID bson.ObjectID
	store.softDeleteFn = func(_ context.Context, id bson.ObjectID) error {
		deletedID = id
		return nil
	}

	require.NoError(t, svc.Delete(ctx, oid.Hex()))
	assert.Equal(t, oid, deletedID)
	require.Len(t, pub.published, 1)
	assert.Equal(t, "project.deleted", pub.published[0].EventType)
}

// --- Config.Validate ---

func TestConfig_Validate_MissingStorage(t *testing.T) {
	cfg := service.Config{
		Storage:        nil,
		Logger:         zap.NewNop(),
		Publisher:      &mockPublisher{},
		BillingChecker: &mockBillingChecker{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Storage is required")
}

func TestConfig_Validate_MissingLogger(t *testing.T) {
	cfg := service.Config{
		Storage:        &mockStorage{},
		Logger:         nil,
		Publisher:      &mockPublisher{},
		BillingChecker: &mockBillingChecker{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Logger is required")
}

func TestConfig_Validate_MissingPublisher(t *testing.T) {
	cfg := service.Config{
		Storage:        &mockStorage{},
		Logger:         zap.NewNop(),
		Publisher:      nil,
		BillingChecker: &mockBillingChecker{},
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Publisher is required")
}

func TestConfig_Validate_MissingBillingChecker(t *testing.T) {
	cfg := service.Config{
		Storage:        &mockStorage{},
		Logger:         zap.NewNop(),
		Publisher:      &mockPublisher{},
		BillingChecker: nil,
	}
	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "BillingChecker is required")
}

// --- New ---

func TestNew_InvalidConfig_ReturnsError(t *testing.T) {
	_, err := service.New(service.Config{})
	require.Error(t, err)
}

// --- Create ---

func TestService_Create_BillingCheckerRejects(t *testing.T) {
	billingErr := fmt.Errorf("project limit reached")
	svc, err := service.New(service.Config{
		Storage:   &mockStorage{},
		Logger:    zap.NewNop(),
		Publisher: &mockPublisher{},
		BillingChecker: &mockBillingChecker{
			checkFn: func(_ context.Context) error { return billingErr },
		},
	})
	require.NoError(t, err)

	ctx := tenantCtx("test-tenant")
	_, createErr := svc.Create(ctx, &project.CreateInput{Name: "My Project"})
	require.ErrorIs(t, createErr, billingErr)
}

func TestService_Create_StorageError(t *testing.T) {
	storageErr := fmt.Errorf("storage failure")
	store := &mockStorage{
		createFn: func(_ context.Context, _ *model.Project) error { return storageErr },
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	_, err := svc.Create(ctx, &project.CreateInput{Name: "My Project"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "storage failure")
}

// --- GetByID ---

func TestService_GetByID_Success(t *testing.T) {
	oid := bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Found"}, nil
		},
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	p, err := svc.GetByID(ctx, oid.Hex())
	require.NoError(t, err)
	assert.Equal(t, oid, p.ID)
	assert.Equal(t, "Found", p.Name)
}

// --- List ---

func TestService_List_DelegatesToStorage(t *testing.T) {
	projects := []*model.Project{
		{ID: bson.NewObjectID(), TenantID: "test-tenant", Name: "Alpha"},
		{ID: bson.NewObjectID(), TenantID: "test-tenant", Name: "Beta"},
	}
	store := &mockStorage{
		findByTenantFn: func(_ context.Context) ([]*model.Project, error) {
			return projects, nil
		},
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	result, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, result, 2)
	assert.Equal(t, "Alpha", result[0].Name)
	assert.Equal(t, "Beta", result[1].Name)
}

// --- Update ---

func TestService_Update_InvalidID_ReturnsErrProjectNotFound(t *testing.T) {
	svc := newTestService(t, &mockStorage{}, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	_, err := svc.Update(ctx, "not-a-valid-id", &project.UpdateInput{})
	require.ErrorIs(t, err, project.ErrProjectNotFound)
}

func TestService_Update_EmptyNameAfterTrim_ReturnsErrProjectNameRequired(t *testing.T) {
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Old"}, nil
		},
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	emptyName := "   "
	_, err := svc.Update(ctx, bson.NewObjectID().Hex(), &project.UpdateInput{Name: &emptyName})
	require.ErrorIs(t, err, project.ErrProjectNameRequired)
}

func TestService_Update_NameTooLong_ReturnsErrProjectNameTooLong(t *testing.T) {
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Old"}, nil
		},
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	longName := strings.Repeat("a", 101)
	_, err := svc.Update(ctx, bson.NewObjectID().Hex(), &project.UpdateInput{Name: &longName})
	require.ErrorIs(t, err, project.ErrProjectNameTooLong)
}

func TestService_Update_DescriptionOnly_NoNameChange(t *testing.T) {
	oid := bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Unchanged"}, nil
		},
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	newDesc := "Updated description"
	result, err := svc.Update(ctx, oid.Hex(), &project.UpdateInput{Description: &newDesc})
	require.NoError(t, err)
	assert.Equal(t, "Unchanged", result.Name)
	assert.Equal(t, "Updated description", result.Description)
}

func TestService_Update_StorageFindByIDError(t *testing.T) {
	findErr := fmt.Errorf("db unavailable")
	store := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*model.Project, error) {
			return nil, findErr
		},
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	newName := "New Name"
	_, err := svc.Update(ctx, bson.NewObjectID().Hex(), &project.UpdateInput{Name: &newName})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db unavailable")
}

func TestService_Update_StorageUpdateError(t *testing.T) {
	updateErr := fmt.Errorf("update failed")
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Old"}, nil
		},
		updateFn: func(_ context.Context, _ *model.Project) error { return updateErr },
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	newName := "New Name"
	_, err := svc.Update(ctx, bson.NewObjectID().Hex(), &project.UpdateInput{Name: &newName})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "update failed")
}

// --- Delete ---

func TestService_Delete_InvalidID_ReturnsErrProjectNotFound(t *testing.T) {
	svc := newTestService(t, &mockStorage{}, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	err := svc.Delete(ctx, "not-a-valid-id")
	require.ErrorIs(t, err, project.ErrProjectNotFound)
}

func TestService_Delete_StorageSoftDeleteError(t *testing.T) {
	deleteErr := fmt.Errorf("soft delete failed")
	store := &mockStorage{
		softDeleteFn: func(_ context.Context, _ bson.ObjectID) error { return deleteErr },
	}
	svc := newTestService(t, store, &mockPublisher{})
	ctx := tenantCtx("test-tenant")

	err := svc.Delete(ctx, bson.NewObjectID().Hex())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "soft delete failed")
}
