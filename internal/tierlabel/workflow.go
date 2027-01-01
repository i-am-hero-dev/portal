package tierlabel

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

const (
	// WorkflowName is the registered name of Workflow.
	WorkflowName = "tier-labels"
	activityName = "tier-labels-sync"
	lookSignal   = "look"
	lookLimit    = 2 * time.Second
)

// Input names the task whose pull requests are labelled.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
}

// Workflow runs one pass at a time for a task, so two writers never cross, and
// one more pass when it was asked for while a pass ran.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 10 * time.Second, MaximumInterval: 10 * time.Minute, MaximumAttempts: 8},
	})
	asked := workflow.GetSignalChannel(ctx, lookSignal)
	for {
		for asked.ReceiveAsync(nil) {
		}
		err := workflow.ExecuteActivity(ctx, activityName, in).Get(ctx, nil)
		if !asked.ReceiveAsync(nil) {
			return err
		}
	}
}

// Register puts the workflow and its activity on the waiter's worker.
func Register(w worker.Registry, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Sync, activityOptions())
}

// Starter asks the waiter for a pass.
type Starter struct {
	TC    client.Client
	Queue string
}

var _ delivery.LabelLooks = (*Starter)(nil)

// Told is what a writer of tier values calls after a write. A failure is only logged:
// the next event of the pull request asks again.
func (s *Starter) Told(log *zap.Logger) func(ctx context.Context, taskID bson.ObjectID) {
	return func(ctx context.Context, taskID bson.ObjectID) {
		// A page waits for the writer of a tier, so Temporal is asked in the background. Look
		// ends by itself, and the sweep makes up for what is lost.
		tenantID, ctx := tenant.Get(ctx), context.WithoutCancel(ctx)
		go func() {
			if err := s.Look(ctx, tenantID, taskID); err != nil {
				logctx.L(ctx, log).Warn("tierlabel: a changed tier is not on the pull requests yet", zap.String("task_id", taskID.Hex()), zap.Error(err))
			}
		}()
	}
}

// Look starts the task's workflow, or has the one that runs make another pass.
func (s *Starter) Look(ctx context.Context, tenantID string, taskID bson.ObjectID) error {
	in := Input{TenantID: tenantID, TaskID: taskID.Hex()}
	id := WorkflowName + "-" + in.TaskID
	// The sweep makes up for a call that is given up on.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookLimit)
	defer cancel()
	_, err := s.TC.SignalWithStartWorkflow(ctx, id, lookSignal, nil,
		client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start the look at tier labels: %w", err)
	}
	return nil
}

func activityOptions() activity.RegisterOptions { return activity.RegisterOptions{Name: activityName} }
