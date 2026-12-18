package prodcheck

import (
	"context"
	"fmt"
	"sort"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// Names of the workflow and its one activity (waiter, main task queue).
const (
	WorkflowName = "task.prod_checks"
	ActivityName = "task.run_prod_checks"
)

// Input names the task whose @prod scenarios are checked.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
}

// Output counts the results, for the caller that waits.
type Output struct {
	Passed int `json:"passed"`
	Failed int `json:"failed"`
}

// Workflow runs the checks in one activity: load, check and store belong
// together (the rule "never compute the same data twice in one workflow").
func Workflow(ctx workflow.Context, in Input) (Output, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		// 20 scenarios × 10 s at most.
		StartToCloseTimeout: 4 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 5 * time.Second},
	})
	var out Output
	if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &out); err != nil {
		return out, fmt.Errorf("run prod checks: %w", err)
	}
	return out, nil
}

// Store is what the activity needs of task storage.
type Store interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
	SetProdChecks(ctx context.Context, taskID bson.ObjectID, checks []model.ProdCheck) error
}

// Register registers the workflow and the activity on the waiter's worker.
// pub announces task.updated so open task pages refresh.
func Register(w worker.Worker, store Store, pub event.Publisher, c *Checker) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Output, error) {
		return runTask(ctx, store, pub, c, in)
	}, activity.RegisterOptions{Name: ActivityName})
}

// runTask checks every @prod scenario of the task and stores the results,
// replacing the old ones (idempotent: a retry overwrites with fresh results).
func runTask(ctx context.Context, store Store, pub event.Publisher, c *Checker, in Input) (Output, error) {
	var out Output
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return out, temporal.NewNonRetryableApplicationError("bad task id or tenant", "BadInput", err)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	t, err := store.FindByID(ctx, id)
	if err != nil {
		return out, fmt.Errorf("load task: %w", err)
	}
	specs := t.ProdScenarios()
	ids := make([]string, 0, len(specs))
	for sid := range specs {
		ids = append(ids, sid)
	}
	sort.Strings(ids) // stable order on the card
	checks := make([]model.ProdCheck, 0, len(ids))
	for _, sid := range ids {
		r := model.WithHistory(t.ProdCheckOf(sid), c.Run(ctx, sid, specs[sid]))
		if r.Pass {
			out.Passed++
		} else {
			out.Failed++
		}
		checks = append(checks, r)
	}
	if err := store.SetProdChecks(ctx, id, checks); err != nil {
		return out, err
	}
	t.ProdChecks = checks
	if evt, eerr := eventmodel.NewEvent("task.updated", in.TenantID, "prod-check", t); eerr == nil {
		if perr := pub.Publish(ctx, evt); perr != nil {
			activity.GetLogger(ctx).Warn("publish task.updated failed", "error", perr.Error())
		}
	}
	return out, nil
}
