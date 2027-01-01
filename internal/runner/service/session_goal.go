package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// GoalStore finds the hosted session of a task and stores its goal.
type GoalStore interface {
	// GoalRun is the live hosted Claude run of a task, nil for none.
	GoalRun(ctx context.Context, tenantID string, task bson.ObjectID) (*model.Run, error)
	// SetGoal stores g if the run still has goal version prev and is not
	// stopping. false: something changed meanwhile, read again.
	SetGoal(ctx context.Context, r *model.Run, prev int64, g *model.SessionGoal) (bool, error)
}

// GoalTasks reads the task that a goal is made of.
type GoalTasks interface {
	FindByID(context.Context, bson.ObjectID) (*taskmodel.Task, error)
}

// GoalRules reads the project's run defaults, which hold the owner's rules.
type GoalRules interface {
	ForProject(context.Context, bson.ObjectID) (*model.RunDefault, error)
}

// SessionGoals keeps the goal of a task's hosted session in step with the
// task and the project's rules.
type SessionGoals struct {
	Store  GoalStore
	Tasks  GoalTasks
	Rules  GoalRules
	Notify interface{ SessionChanged(tenantID, taskID string) } // optional
}

// Build is the goal text of a task as it stands now.
func (s SessionGoals) Build(ctx context.Context, t *taskmodel.Task) (string, error) {
	d, err := s.Rules.ForProject(ctx, t.ProjectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		err = nil
	}
	if err != nil {
		return "", fmt.Errorf("read the session rules: %w", err)
	}
	rules := ""
	if d != nil {
		rules = d.GoalRules
	}
	return goalText(rules, t)
}

// Refresh gives the task's live session a new goal version when its text
// changed. The run is read before the task, and the write fails if another
// version came in between: so an older reading of the task never wins.
func (s SessionGoals) Refresh(ctx context.Context, taskID bson.ObjectID) error {
	for range 8 {
		r, err := s.Store.GoalRun(ctx, tenant.MustGet(ctx), taskID)
		if err != nil || r == nil {
			return err
		}
		t, err := s.Tasks.FindByID(ctx, taskID)
		if err != nil {
			return fmt.Errorf("read the task of a session: %w", err)
		}
		if taskmodel.IsClosed(t.Status) {
			return nil // the session is being stopped, not redirected
		}
		text, err := s.Build(ctx, t)
		if err != nil {
			return err
		}
		next := &model.SessionGoal{Version: 1, Text: text, At: utc.Now(), Epoch: r.LeaseEpoch}
		if g := r.Goal; g != nil {
			if g.Text == text {
				return nil
			}
			next.Version = g.Version + 1
		}
		ok, err := s.Store.SetGoal(ctx, r, next.Version-1, next)
		if err != nil {
			return err
		}
		if ok {
			if s.Notify != nil {
				s.Notify.SessionChanged(r.TenantID, r.TaskID.Hex())
			}
			return nil
		}
	}
	return errx.Conflict("the session's goal keeps changing")
}

// RefreshRun is Refresh for the durable check of a run, which has no request
// and so no tenant in its context. It also picks up changed rules.
func (s SessionGoals) RefreshRun(ctx context.Context, r *model.Run) error {
	if !r.TakesGoal() || r.TaskStop || r.CancelRequested || !model.IsLive(r.State) {
		return nil
	}
	return s.Refresh(tenant.Set(ctx, r.TenantID), r.TaskID)
}

// SetGoals gives queued sessions their first goal.
func (s *Runs) SetGoals(g *SessionGoals) { s.goals = g }

// applyGoal puts version 1 on a run that is being queued. Unlike the tier
// line it is no hint: a session without its rules must not start.
func (s *Runs) applyGoal(ctx context.Context, t *taskmodel.Task, r *model.Run) error {
	if s.goals == nil || !r.TakesGoal() {
		return nil
	}
	text, err := s.goals.Build(ctx, t)
	if err != nil {
		return err
	}
	r.Goal = &model.SessionGoal{Version: 1, Text: text, At: s.timeFn()}
	return nil
}
