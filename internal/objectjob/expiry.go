package objectjob

import (
	"context"
	"errors"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Expiry runs one job for an uploaded object after a while: it removes what
// nobody took.
type Expiry struct {
	Client client.Client
	Queue  string
	Kind   string
	After  time.Duration
}

// Schedule is safe to repeat for the same upload.
func (e Expiry) Schedule(ctx context.Context, in StagedInput) error {
	_, err := e.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: e.Kind + "-expire-" + in.LinkID.Hex(), TaskQueue: e.Queue, StartDelay: e.After,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, e.Kind+".expire_upload", in)
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &started) {
		return nil
	}
	return err
}

func expire(ctx workflow.Context, in StagedInput, kind string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumInterval: 10 * time.Minute}, // until it is done
	})
	return workflow.ExecuteActivity(ctx, kind+".expire_one", in).Get(ctx, nil)
}

// RegisterExpiry registers the delayed job of a kind of uploads.
func RegisterExpiry(w worker.Worker, kind string, job func(context.Context, StagedInput) error) {
	w.RegisterWorkflowWithOptions(func(ctx workflow.Context, in StagedInput) error {
		return expire(ctx, in, kind)
	}, workflow.RegisterOptions{Name: kind + ".expire_upload"})
	w.RegisterActivityWithOptions(job, activity.RegisterOptions{Name: kind + ".expire_one"})
}
