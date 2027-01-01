package ghinstall

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const (
	verifyActivity = "github.install.verify.activity"
	failActivity   = "github.install.verify.failed"
)

func verifyWorkflow(ctx workflow.Context, in verificationInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 75 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	if err := workflow.ExecuteActivity(ctx, verifyActivity, in).Get(ctx, nil); err != nil {
		// OAuth codes are single-use. Report an interrupted attempt rather
		// than retrying the exchange with an already consumed code.
		return workflow.ExecuteActivity(ctx, failActivity, in).Get(ctx, nil)
	}
	return nil
}

func RegisterVerification(w worker.Worker, j *Jobs, binder *Service) {
	w.RegisterWorkflowWithOptions(verifyWorkflow, workflow.RegisterOptions{Name: verificationWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context, in verificationInput) error {
		return j.verify(ctx, in, binder)
	}, activity.RegisterOptions{Name: verifyActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in verificationInput) error {
		return j.cache.Set(ctx, in.key(), verificationFailed, verificationTTL).Err()
	}, activity.RegisterOptions{Name: failActivity})
}
