package testtrain

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Names on the waiter's main task queue.
const (
	WorkflowName = "testtrain.follow"
	lookActivity = "testtrain.look"
	lookSignal   = "look"
)

// ActorID is who moves a task because of its tests.
const ActorID = "tests"

const (
	// lookEvery covers a wake-up that got lost and a machine that went silent.
	lookEvery = time.Minute
	// settle is how many looks in a row wait for the plan of a newer hand-over.
	settle = 15
	// looks is how many one history holds.
	looks = 300
)

// Input names a train.
type Input struct {
	TenantID string `json:"tenantID"`
	ID       string `json:"id"`
}

// Workflow looks at a train until its jobs ended and the task knows it.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 5},
	})
	wake := workflow.GetSignalChannel(ctx, lookSignal)
	settling := 0
	for range looks {
		for wake.ReceiveAsync(nil) { // this look answers them all
		}
		var step string
		if err := workflow.ExecuteActivity(ctx, lookActivity, in).Get(ctx, &step); err != nil {
			var app *temporal.ApplicationError
			if ctx.Err() != nil || (errors.As(err, &app) && app.NonRetryable()) {
				return fmt.Errorf("look at a test train: %w", err)
			}
			// Nobody else would start the review or give up a job that waits.
			workflow.GetLogger(ctx).Warn("a test train is looked at again", "error", err)
			step = Working
		}
		if settling++; step != Settling {
			settling = 0
		}
		if step == Over || settling >= settle {
			if wake.Len() == 0 {
				return nil
			}
			continue
		}
		if _, err := workflow.AwaitWithTimeout(ctx, lookEvery, func() bool { return wake.Len() > 0 }); err != nil {
			return err
		}
	}
	return workflow.NewContinueAsNewError(ctx, WorkflowName, in)
}

// Register registers the workflow and its activity.
func (l *Looker) Register(w worker.Registry) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (string, error) {
		id, err := bson.ObjectIDFromHex(in.ID)
		if err != nil || in.TenantID == "" {
			return "", temporal.NewNonRetryableApplicationError("bad test train input", "BadInput", err)
		}
		return l.Look(actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: ActorID, Type: actor.TypeSystem, Name: "tests"}), in.TenantID, id)
	}, activity.RegisterOptions{Name: lookActivity})
}

// Starter reaches the workflows of trains.
type Starter struct {
	TC    client.Client
	Queue string
}

func workflowID(t *Train) string { return "test-train-" + t.ID.Hex() }

// Watch starts the workflow of the train, or has the one that runs look now.
func (s *Starter) Watch(ctx context.Context, t *Train) error {
	in, opts := Input{TenantID: t.TenantID, ID: t.ID.Hex()}, client.StartWorkflowOptions{ID: workflowID(t), TaskQueue: s.Queue}
	if _, err := s.TC.SignalWithStartWorkflow(ctx, opts.ID, lookSignal, nil, opts, WorkflowName, in); err != nil {
		return fmt.Errorf("start the workflow of a test train: %w", err)
	}
	return nil
}

// Wake has the running workflow look now. One that is over needs no look.
func (s *Starter) Wake(ctx context.Context, t *Train) error {
	err := s.TC.SignalWorkflow(ctx, workflowID(t), "", lookSignal, nil)
	var gone *serviceerror.NotFound
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("wake the workflow of a test train: %w", err)
	}
	return nil
}
