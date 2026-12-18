package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// runScopeStore is the Mongo storage's run-scope write.
type runScopeStore interface {
	SetRunScope(ctx context.Context, taskID bson.ObjectID, scope []model.RunScopeEntry) error
}

// SetRunScope replaces the extra projects a run on the task may reach
// (HERO-286, see task.RunScopeEditor). The caller checks that the owner
// asks; here only the keys are validated and must name existing projects.
func (s *TaskService) SetRunScope(ctx context.Context, taskID string, scope []model.RunScopeEntry, projectExists func(context.Context, string) bool) (*model.Task, error) {
	store, ok := s.storage.(runScopeStore)
	if !ok {
		return nil, errors.New("run scope: storage cannot store it")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	clean, err := checkedRunScope(ctx, scope, projectExists)
	if err != nil {
		return nil, err
	}
	if err := store.SetRunScope(ctx, oid, clean); err != nil {
		return nil, err
	}
	return s.storage.FindByID(ctx, oid)
}

// CheckRunScope runs SetRunScope's checks (shape, known projects) and
// stores nothing; update_task calls it before it writes any field.
func (s *TaskService) CheckRunScope(ctx context.Context, scope []model.RunScopeEntry, projectExists func(context.Context, string) bool) error {
	_, err := checkedRunScope(ctx, scope, projectExists)
	return err
}

// checkedRunScope normalizes the scope and refuses unknown projects.
func checkedRunScope(ctx context.Context, scope []model.RunScopeEntry, projectExists func(context.Context, string) bool) ([]model.RunScopeEntry, error) {
	clean, err := model.NormalizeRunScope(scope)
	if err != nil {
		return nil, errx.Validation(err.Error())
	}
	for _, e := range clean {
		if projectExists != nil && !projectExists(ctx, e.Project) {
			return nil, errx.Validation("run scope: no project " + e.Project)
		}
	}
	return clean, nil
}

// runApprovalStore is the Mongo storage's approval and schedule queries.
type runApprovalStore interface {
	SetRunApproval(ctx context.Context, taskID bson.ObjectID, a *model.RunApproval) error
	FindScheduledRuns(ctx context.Context, now time.Time, limit int64) ([]*model.Task, error)
}

// ApproveRun records the owner's yes to the task's template (HERO-286).
func (s *TaskService) ApproveRun(ctx context.Context, taskID string, a *model.RunApproval) error {
	store, ok := s.storage.(runApprovalStore)
	if !ok {
		return errors.New("run approval: storage cannot store it")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	return store.SetRunApproval(ctx, oid, a)
}

// ScheduledRunTasks lists the due repeating tasks with an approved
// template (HERO-286), at most limit.
func (s *TaskService) ScheduledRunTasks(ctx context.Context, now time.Time, limit int64) ([]*model.Task, error) {
	store, ok := s.storage.(runApprovalStore)
	if !ok {
		return nil, nil
	}
	return store.FindScheduledRuns(ctx, now, limit)
}
