package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// mockStorage implements task.Storage with injectable functions.
type mockStorage struct {
	removedTags           []taskmodel.TagPair // RemoveTag calls, in order
	setTags               []taskmodel.TagPair // SetTag calls, in order
	createFn              func(ctx context.Context, t *taskmodel.Task) error
	findByIDFn            func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	findByKeyFn           func(ctx context.Context, key string) (*taskmodel.Task, error)
	findByProjectFn       func(ctx context.Context, projectID bson.ObjectID) ([]*taskmodel.Task, error)
	findByParentIDFn      func(ctx context.Context, parentID bson.ObjectID) ([]*taskmodel.Task, error)
	countByParentStatusFn func(ctx context.Context, parentID bson.ObjectID, status string) (int64, error)
	// countSubtasksFn defaults to "one done subtask per parent", so auto-complete tests run.
	countSubtasksFn   func(ctx context.Context, parentIDs []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error)
	updateFn          func(ctx context.Context, t *taskmodel.Task) error
	softDeleteFn      func(ctx context.Context, id bson.ObjectID) error
	nextNumberFn      func(ctx context.Context, projectID bson.ObjectID) (int64, error)
	addReferenceFn    func(ctx context.Context, taskID bson.ObjectID, ref *taskmodel.Reference) error
	removeReferenceFn func(ctx context.Context, taskID bson.ObjectID, url string) error
	ensureIndexesFn   func(ctx context.Context) error
	// claim hooks; nil keeps the permissive defaults
	setClaimFn        func(ctx context.Context, id bson.ObjectID, c *taskmodel.Claim, now time.Time) (bool, error)
	clearClaimFn      func(ctx context.Context, id bson.ObjectID, actorID, ownerID string, force bool) error
	clearClaimExactFn func(ctx context.Context, id bson.ObjectID, actorID string, claimedAt time.Time) error
	renewClaimFn      func(ctx context.Context, id bson.ObjectID, now, until time.Time) (bool, error)
}

func (m *mockStorage) Create(ctx context.Context, t *taskmodel.Task) error {
	if m.createFn == nil {
		panic("mockStorage.createFn is nil — set it in the test")
	}
	return m.createFn(ctx, t)
}

func (m *mockStorage) FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	if m.findByIDFn == nil {
		panic("mockStorage.findByIDFn is nil — set it in the test")
	}
	return m.findByIDFn(ctx, id)
}

func (m *mockStorage) FindByKey(ctx context.Context, key string) (*taskmodel.Task, error) {
	if m.findByKeyFn == nil {
		panic("mockStorage.findByKeyFn is nil — set it in the test")
	}
	return m.findByKeyFn(ctx, key)
}

func (m *mockStorage) FindByProjectID(ctx context.Context, pid bson.ObjectID) ([]*taskmodel.Task, error) {
	if m.findByProjectFn == nil {
		panic("mockStorage.findByProjectIDFn is nil — set it in the test")
	}
	return m.findByProjectFn(ctx, pid)
}

func (m *mockStorage) Update(ctx context.Context, t *taskmodel.Task) error {
	if m.updateFn == nil {
		panic("mockStorage.updateFn is nil — set it in the test")
	}
	return m.updateFn(ctx, t)
}

func (m *mockStorage) SoftDeleteByProject(context.Context, bson.ObjectID) error {
	panic("mockStorage.SoftDeleteByProject is not used by the task service")
}

func (m *mockStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	if m.softDeleteFn == nil {
		panic("mockStorage.softDeleteFn is nil — set it in the test")
	}
	return m.softDeleteFn(ctx, id)
}

func (m *mockStorage) NextNumber(ctx context.Context, pid bson.ObjectID) (int64, error) {
	if m.nextNumberFn == nil {
		panic("mockStorage.nextNumberFn is nil — set it in the test")
	}
	return m.nextNumberFn(ctx, pid)
}

func (m *mockStorage) FindByParentID(ctx context.Context, parentID bson.ObjectID) ([]*taskmodel.Task, error) {
	if m.findByParentIDFn == nil {
		return nil, nil
	}
	return m.findByParentIDFn(ctx, parentID)
}

func (m *mockStorage) CountByParentAndStatus(ctx context.Context, parentID bson.ObjectID, status string) (int64, error) {
	if m.countByParentStatusFn == nil {
		return 0, nil
	}
	return m.countByParentStatusFn(ctx, parentID, status)
}

func (m *mockStorage) AddReference(ctx context.Context, taskID bson.ObjectID, ref *taskmodel.Reference) error {
	if m.addReferenceFn == nil {
		panic("mockStorage.addReferenceFn is nil — set it in the test")
	}
	return m.addReferenceFn(ctx, taskID, ref)
}

func (m *mockStorage) RemoveReference(ctx context.Context, taskID bson.ObjectID, url string) error {
	if m.removeReferenceFn == nil {
		panic("mockStorage.removeReferenceFn is nil — set it in the test")
	}
	return m.removeReferenceFn(ctx, taskID, url)
}

func (m *mockStorage) EnsureIndexes(ctx context.Context) error {
	if m.ensureIndexesFn != nil {
		return m.ensureIndexesFn(ctx)
	}
	return nil
}

func (m *mockStorage) EnsureRecoveryIndexes(_ context.Context) error { return nil }

// mockProjectStorage implements project.Storage with injectable functions.
type mockProjectStorage struct {
	findByIDFn func(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error)
}

func (m *mockProjectStorage) Create(_ context.Context, _ *projectmodel.Project) error { return nil }
func (m *mockProjectStorage) FindByID(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
	if m.findByIDFn == nil {
		panic("mockProjectStorage.findByIDFn is nil — set it in the test")
	}
	return m.findByIDFn(ctx, id)
}

func (m *mockProjectStorage) FindByTenant(_ context.Context) ([]*projectmodel.Project, error) {
	return nil, nil
}
func (m *mockProjectStorage) Update(_ context.Context, _, _ *projectmodel.Project) error { return nil }
func (m *mockProjectStorage) SoftDelete(_ context.Context, _ bson.ObjectID) error     { return nil }
func (m *mockProjectStorage) CountByTenant(_ context.Context) (int64, error)          { return 0, nil }
func (m *mockProjectStorage) EnsureIndexes(_ context.Context) error                   { return nil }
func (*mockProjectStorage) UsedKeys(context.Context, []string) (map[string]bool, error) {
	return nil, nil
}

func (m *mockProjectStorage) ListAllProjects(_ context.Context) ([]*projectmodel.Project, error) {
	return nil, nil
}

// mockPublisher implements event.Publisher.
type mockPublisher struct {
	mu        sync.Mutex // effects publish beside one another
	published []*model.Event
}

func (m *mockPublisher) Publish(_ context.Context, evt *model.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.published = append(m.published, evt)
	return nil
}

func (m *mockPublisher) Close() error { return nil }

func testCtx() context.Context {
	return tenant.Set(context.Background(), "tenant-1")
}

func newTestService(t *testing.T, ts task.Storage, ps project.Storage) (*TaskService, *mockPublisher) {
	t.Helper()
	pub := &mockPublisher{}
	svc, err := New(Config{
		Storage:        ts,
		ProjectStorage: ps,
		Publisher:      pub,
		AuditService:   audit.NewNoOpService(),
		Logger:         zap.NewNop(),
	})
	require.NoError(t, err)
	return svc, pub
}

// mockAuditService captures audit entries for verification.
type mockAuditService struct {
	entries []*auditmodel.Audit
}

func (m *mockAuditService) Insert(_ context.Context, a *auditmodel.Audit) {
	m.entries = append(m.entries, a)
}

// newTestServiceWithAudit creates a test service with a mock audit service.
func newTestServiceWithAudit(t *testing.T, ts *mockStorage, ps *mockProjectStorage) (*TaskService, *mockPublisher, *mockAuditService) { //nolint:unparam // mockPublisher needed for future tests
	t.Helper()
	pub := &mockPublisher{}
	auditMock := &mockAuditService{}
	svc, err := New(Config{
		Storage:        ts,
		ProjectStorage: ps,
		Publisher:      pub,
		AuditService:   auditMock,
		Logger:         zap.NewNop(),
	})
	require.NoError(t, err)
	return svc, pub, auditMock
}
