package reaction

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names of the look at pushed work on the waiter's main task queue.
const (
	PushedWorkflowName   = "reaction.pushed"
	pushedActivity       = "reaction.pushed_look"
	pushedFailedActivity = "reaction.pushed_failed"
	// pushedSignal carries a Push.
	pushedSignal = "pushed"
)

const (
	// graceBefore is Grace of the workflows that began with one wait for the whole task.
	graceBefore = 10 * time.Minute
	// pushedLookEvery is how often work is looked at again that cannot be asked for yet.
	pushedLookEvery = 5 * time.Minute
	// pushedTime ends that: it is as long as a review may take.
	pushedTime = 24 * time.Hour
)

// PushedInput names a task. What was pushed comes with the signals.
type PushedInput struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
}

// PushedWorkflow looks at the pushed work of one task when nothing was pushed for Grace.
// There is one per task, with a wait for each pull request and default branch: a push
// restarts the wait of its own, and the newest commit there gets the review.
func PushedWorkflow(ctx workflow.Context, in PushedInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 5},
	})
	came := workflow.GetSignalChannel(ctx, pushedSignal)
	if workflow.GetVersion(ctx, "wait-per-line", workflow.DefaultVersion, 1) >= 1 {
		return pushedByLine(ctx, in, came)
	}
	return pushedByTask(ctx, in, came)
}

// pushedByTask is the workflow as it was: each push restarts the wait of the whole task.
func pushedByTask(ctx workflow.Context, in PushedInput, came workflow.ReceiveChannel) error {
	more := func(d time.Duration) (bool, error) {
		return workflow.AwaitWithTimeout(ctx, d, func() bool { return came.Len() > 0 })
	}
	var pushes []Push
	for {
		for {
			var x Push // a new one each time: a field that is not sent would keep its value
			if !came.ReceiveAsync(&x) {
				break
			}
			pushes = append(pushes, x)
		}
		again, err := more(graceBefore)
		if err != nil {
			return fmt.Errorf("wait for a hand-over: %w", err)
		}
		for until := workflow.Now(ctx).Add(pushedTime); !again; {
			s, serr := lookAtPushed(ctx, in, pushes)
			if serr != nil {
				return serr
			}
			late := !workflow.Now(ctx).Before(until)
			if s.Outcome == Later && late {
				if err = sayPushedFailed(ctx, in, s.Why); err != nil {
					return err
				}
			}
			if s.Outcome != Later || late {
				if came.Len() == 0 {
					return nil
				}
				break
			}
			if again, err = more(pushedLookEvery); err != nil {
				return fmt.Errorf("wait for another look: %w", err)
			}
		}
	}
}

func sayPushedFailed(ctx workflow.Context, in PushedInput, why string) error {
	if err := workflow.ExecuteActivity(ctx, pushedFailedActivity, in, why).Get(ctx, nil); err != nil {
		return fmt.Errorf("say that pushed work got no review: %w", err)
	}
	return nil
}

var _ delivery.PushedWork = (*Starter)(nil)

// Pushed implements delivery.PushedWork.
func (s *Starter) Pushed(ctx context.Context, taskID bson.ObjectID, w delivery.PushedWorkOf) error {
	in := PushedInput{TenantID: tenant.MustGet(ctx), TaskID: taskID.Hex()}
	at := w.At
	if at.IsZero() {
		at = utc.Now()
	}
	opts := client.StartWorkflowOptions{ID: "reaction-pushed-" + in.TaskID, TaskQueue: s.Queue}
	if _, err := s.TC.SignalWithStartWorkflow(ctx, opts.ID, pushedSignal, Push{Repo: w.Repo, SHAs: w.SHAs, PR: w.PR, At: at}, opts, PushedWorkflowName, in); err != nil {
		return fmt.Errorf("start the look at pushed work: %w", err)
	}
	return nil
}

func (k *Worker) pushed(ctx context.Context, in PushedInput, pushes []Push) (s Step, err error) {
	err = k.ofPushed(ctx, in, func(ctx context.Context, id bson.ObjectID) error {
		s, err = k.Pushed.Look(ctx, in.TenantID, id, pushes)
		return err
	})
	return s, err
}

func (k *Worker) pushedFailed(ctx context.Context, in PushedInput, why string) error {
	return k.ofPushed(ctx, in, func(ctx context.Context, id bson.ObjectID) error {
		return k.Effects.PushNotReviewed(ctx, id, activity.GetInfo(ctx).WorkflowExecution.RunID, why)
	})
}

func (k *Worker) ofPushed(ctx context.Context, in PushedInput, do func(context.Context, bson.ObjectID) error) error {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("bad input about pushed work", "BadInput", err)
	}
	return do(asReviewer(ctx, in.TenantID), id)
}
