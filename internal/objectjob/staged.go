package objectjob

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const uploadedSignal = "uploaded"

type StagedInput struct {
	TenantID string
	LinkID   bson.ObjectID
	Deadline time.Time
}

type StagedUploads interface {
	Start(context.Context, StagedInput) error
	Complete(context.Context, StagedInput) error
}

type TemporalStaging struct {
	Client client.Client
	Queue  string
	Kind   string
}

func stageID(kind string, in StagedInput) string { return kind + "-direct-" + in.LinkID.Hex() }
func stageWorkflow(kind string) string           { return kind + ".verify_direct_upload" }
func Key(kind string, id bson.ObjectID) string   { return "staged/" + kind + "/" + id.Hex() }

func (s TemporalStaging) Start(ctx context.Context, in StagedInput) error {
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: stageID(s.Kind, in), TaskQueue: s.Queue,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		WorkflowExecutionTimeout: 10 * time.Minute,
	}, stageWorkflow(s.Kind), in)
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &started) {
		return nil
	}
	return err
}

func (s TemporalStaging) Complete(ctx context.Context, in StagedInput) error {
	return s.Client.SignalWorkflow(ctx, stageID(s.Kind, in), "", uploadedSignal, true)
}

func waitStaged(ctx workflow.Context, in StagedInput, kind string) error {
	timer := workflow.NewTimer(ctx, in.Deadline.Sub(workflow.Now(ctx)))
	signal := workflow.GetSignalChannel(ctx, uploadedSignal)
	uploaded := false
	workflow.NewSelector(ctx).AddReceive(signal, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(ctx, &uploaded)
	}).AddFuture(timer, func(workflow.Future) {}).Select(ctx)

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 45 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	reason := "the upload was not completed in time; ask for a new link"
	if uploaded {
		if err := workflow.ExecuteActivity(actx, kind+".verify_staged", in).Get(actx, nil); err == nil {
			reason = ""
		} else {
			reason = "the upload could not be checked; ask for a new link and send the file again"
		}
	}
	var statusErr error
	if reason != "" {
		statusErr = workflow.ExecuteActivity(actx, kind+".fail_staged", in, reason).Get(actx, nil)
	}
	// Delete after the PUT grant expires so it cannot recreate the staged key.
	if err := timer.Get(ctx, nil); err != nil {
		return err
	}
	cleanupErr := workflow.ExecuteActivity(actx, kind+".cleanup_staged", in).Get(actx, nil)
	return errors.Join(statusErr, cleanupErr)
}

// RegisterStaging waits for the upload to complete, verifies it, and
// removes the staging object after the write grant can no longer be reused.
func RegisterStaging(w worker.Worker, kind string, verify func(context.Context, StagedInput) error,
	fail func(context.Context, StagedInput, string) error, cleanup func(context.Context, StagedInput) error) {
	w.RegisterWorkflowWithOptions(func(ctx workflow.Context, in StagedInput) error {
		return waitStaged(ctx, in, kind)
	}, workflow.RegisterOptions{Name: stageWorkflow(kind)})
	w.RegisterActivityWithOptions(verify, activity.RegisterOptions{Name: kind + ".verify_staged"})
	w.RegisterActivityWithOptions(fail, activity.RegisterOptions{Name: kind + ".fail_staged"})
	w.RegisterActivityWithOptions(cleanup, activity.RegisterOptions{Name: kind + ".cleanup_staged"})
}
