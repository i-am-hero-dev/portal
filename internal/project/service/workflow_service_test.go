package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/service"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// mockTaskStorage implements task.Storage for workflow tests.
type mockTaskStorage struct {
	byStatus map[string]int
}

func (m *mockTaskStorage) Create(_ context.Context, _ *taskmodel.Task) error { return nil }
func (m *mockTaskStorage) FindByID(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) FindByKey(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) FindByProjectID(context.Context, bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) FindByParentID(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) CountByParentAndStatus(_ context.Context, _ bson.ObjectID, _ string) (int64, error) {
	return 0, nil
}
func (m *mockTaskStorage) Update(_ context.Context, _ *taskmodel.Task) error        { return nil }
func (m *mockTaskStorage) SoftDelete(_ context.Context, _ bson.ObjectID) error      { return nil }
func (m *mockTaskStorage) SoftDeleteByProject(context.Context, bson.ObjectID) error { return nil }
func (m *mockTaskStorage) NextNumber(_ context.Context, _ bson.ObjectID) (int64, error) {
	return 0, nil
}

func (m *mockTaskStorage) AddReference(_ context.Context, _ bson.ObjectID, _ *taskmodel.Reference) error {
	return nil
}

func (m *mockTaskStorage) RemoveReference(_ context.Context, _ bson.ObjectID, _ string) error {
	return nil
}
func (m *mockTaskStorage) EnsureIndexes(_ context.Context) error         { return nil }
func (m *mockTaskStorage) EnsureRecoveryIndexes(_ context.Context) error { return nil }
func (m *mockTaskStorage) FindCompletedSince(_ context.Context, _ bson.ObjectID, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) FindCreatedSince(_ context.Context, _ bson.ObjectID, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) FindStaleByStatus(_ context.Context, _ bson.ObjectID, _ string, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) MarkStale(_ context.Context, _ bson.ObjectID, _ time.Time, _ int) error {
	return nil
}
func (m *mockTaskStorage) ClearStale(_ context.Context, _ bson.ObjectID) error { return nil }
func (m *mockTaskStorage) FindStaleByProject(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

var _ task.Storage = (*mockTaskStorage)(nil)

func newTestServiceWithTasks(t *testing.T, store project.Storage, taskStore task.Storage) *service.ProjectService {
	t.Helper()
	svc, err := service.New(service.Config{
		Storage:        store,
		TaskStorage:    taskStore,
		Logger:         zap.NewNop(),
		Publisher:      &mockPublisher{},
		BillingChecker: &mockBillingChecker{},
	})
	require.NoError(t, err)
	return svc
}

func TestProjectService_UpdateWorkflow_Valid(t *testing.T) {
	projectOID := bson.NewObjectID()
	var savedProject *model.Project
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Test"}, nil
		},
		updateFn: func(_ context.Context, p *model.Project) error {
			savedProject = p
			return nil
		},
	}
	svc := newTestServiceWithTasks(t, store, &mockTaskStorage{})

	wf := taskmodel.DefaultWorkflow()
	err := svc.UpdateWorkflow(tenantCtx("test-tenant"), projectOID.Hex(), wf)
	require.NoError(t, err)
	require.NotNil(t, savedProject)
	require.NotNil(t, savedProject.Settings.StatusWorkflow)
	assert.Equal(t, wf.Statuses, savedProject.Settings.StatusWorkflow.Statuses)
}

func TestProjectService_UpdateWorkflow_Invalid(t *testing.T) {
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant"}, nil
		},
	}
	svc := newTestServiceWithTasks(t, store, &mockTaskStorage{})

	// Workflow with only 1 status is invalid.
	wf := &taskmodel.StatusWorkflow{
		Statuses: []string{"only"},
	}
	err := svc.UpdateWorkflow(tenantCtx("test-tenant"), bson.NewObjectID().Hex(), wf)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least 2 statuses")
}

func (m *mockTaskStorage) CountWorkStatuses(context.Context, bson.ObjectID) (map[string]int, error) {
	return m.byStatus, nil
}

// Only a status that the change takes out can be in the way of it.
func TestProjectService_UpdateWorkflow_StatusInUse(t *testing.T) {
	flow := func(statuses ...string) *taskmodel.StatusWorkflow {
		return &taskmodel.StatusWorkflow{Statuses: statuses, Transitions: map[string][]string{"todo": {"done"}}}
	}
	for name, tc := range map[string]struct {
		now, next *taskmodel.StatusWorkflow
		tasks     map[string]int
		refused   string
	}{
		"one task":                     {next: flow("todo", "review", "done"), tasks: map[string]int{"in_progress": 1, "todo": 4}, refused: "in_progress (1 task)"},
		"several statuses":             {next: flow("todo", "done"), tasks: map[string]int{"review": 3, "in_progress": 1}, refused: "in_progress (1 task), review (3 tasks)"},
		"nobody has it":                {next: flow("todo", "done"), tasks: map[string]int{"todo": 2, "done": 1}},
		"built-in statuses":            {next: flow("todo", "done"), tasks: map[string]int{"cancelled": 1, "someday": 2}},
		"a built-in one was listed":    {now: flow("todo", "cancelled", "done"), next: flow("todo", "done"), tasks: map[string]int{"cancelled": 1}},
		"a status lost before":         {now: flow("todo", "waiting", "done"), next: flow("todo", "done"), tasks: map[string]int{"blocked": 1}},
		"own workflow, a used one out": {now: flow("todo", "waiting", "done"), next: flow("todo", "done"), tasks: map[string]int{"waiting": 2}, refused: "waiting (2 tasks)"},
	} {
		t.Run(name, func(t *testing.T) {
			saved := false
			store := &mockStorage{
				findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
					return &model.Project{ID: id, TenantID: "test-tenant", Settings: model.Settings{StatusWorkflow: tc.now}}, nil
				},
				updateFn: func(context.Context, *model.Project) error { saved = true; return nil },
			}
			svc := newTestServiceWithTasks(t, store, &mockTaskStorage{byStatus: tc.tasks})
			err := svc.UpdateWorkflow(tenantCtx("test-tenant"), bson.NewObjectID().Hex(), tc.next)
			assert.Equal(t, tc.refused == "", saved)
			if tc.refused == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, project.ErrStatusInUse)
			assert.Equal(t, "cannot remove a status that tasks still have, subtasks included: "+tc.refused, err.Error())
		})
	}
}

func (m *mockTaskStorage) SetTag(_ context.Context, _ bson.ObjectID, _ taskmodel.TagPair, _, _ string) error {
	return nil
}

func (m *mockTaskStorage) RemoveTag(_ context.Context, _ bson.ObjectID, _ taskmodel.TagPair, _, _ string) error {
	return nil
}

func (m *mockTaskStorage) FindWorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockTaskStorage) CountSubtasks(_ context.Context, _ []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockTaskStorage) CountProjectSteps(_ context.Context, _ []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockTaskStorage) SetClaim(_ context.Context, _ bson.ObjectID, _ *taskmodel.Claim, _ time.Time) (bool, error) {
	return true, nil
}

func (m *mockTaskStorage) ClearClaim(_ context.Context, _ bson.ObjectID, _, _ string, _ bool) error {
	return nil
}

func (m *mockTaskStorage) RenewClaim(_ context.Context, _ bson.ObjectID, _, _ time.Time) (bool, error) {
	return false, nil
}

func (m *mockTaskStorage) AppendClaimEvent(_ context.Context, _ bson.ObjectID, _ taskmodel.ClaimEvent) error {
	return nil
}

func (m *mockTaskStorage) AddLink(_ context.Context, _ bson.ObjectID, _ taskmodel.Link, _ taskmodel.LinkChange) error {
	return nil
}

func (m *mockTaskStorage) RemoveLink(_ context.Context, _ bson.ObjectID, _ string, _ taskmodel.LinkChange) error {
	return nil
}

func (m *mockTaskStorage) ClearClaimExact(_ context.Context, _ bson.ObjectID, _ string, _ time.Time) error {
	return nil
}
