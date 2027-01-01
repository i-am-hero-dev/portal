// Package temporal wakes the orchestrators: one workflow per project looks for
// news when it is told that something happened, and when the heartbeat is due.
package temporal

import (
	"time"

	"go.temporal.io/sdk/activity"
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/orchestrator"
)

// Names of the workflow, its activity and its signal.
const (
	WorkflowName = "orchestrator.wake"
	ActivityName = "orchestrator.look"
	Signal       = "look"
)

const (
	// Gather is how long events of one moment are waited for, so that they
	// start one run.
	Gather = 10 * time.Second
	// rounds keeps the history of the workflow short.
	rounds = 200
)

// Input names the project.
type Input struct {
	TenantID  string `json:"tenantID"`
	ProjectID string `json:"projectID"`
	// Unsent are the budget notices that are still to be written.
	Unsent []orchestrator.BudgetNotice `json:"unsent,omitempty"`
}

// News is what a signal brings; most bring nothing.
type News struct {
	Unsent []orchestrator.BudgetNotice `json:"unsent,omitempty"`
}

// Next is when to look again when nothing happens before.
type Next struct {
	Over bool          `json:"over,omitempty"` // off or paused: a step of the owner starts the workflow again
	Wait time.Duration `json:"wait,omitempty"`
	// Unsent are the notices for the next look.
	Unsent []orchestrator.BudgetNotice `json:"unsent,omitempty"`
}

// Workflow looks, waits for a signal or the time, and looks again. What
// happened is not in the signal: the activity reads it from stored data, so a
// signal can come twice or join others. The budget notices that could not be
// written are the exception: the workflow keeps them from look to look.
func Workflow(ctx workflow.Context, in Input) error {
	look := workflow.GetSignalChannel(ctx, Signal)
	act := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 5 * time.Minute},
	})
	for range rounds {
		// Drained before the wait: a signal that comes during it gets a look of
		// its own, which is then late enough to see what the signal is about.
		in.take(look)
		if err := workflow.Sleep(ctx, Gather); err != nil {
			return err
		}
		if workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			break
		}
		var next Next
		if err := workflow.ExecuteActivity(act, ActivityName, in).Get(ctx, &next); err != nil {
			return err
		}
		in.Unsent = next.Unsent
		if next.Over {
			if look.Len() == 0 {
				return nil
			}
			continue
		}
		timer, stop := workflow.WithCancel(ctx)
		workflow.NewSelector(ctx).
			AddReceive(look, func(workflow.ReceiveChannel, bool) {}).
			AddFuture(workflow.NewTimer(timer, next.Wait), func(workflow.Future) {}).
			Select(ctx)
		stop()
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	in.take(look) // the next run gets the notices, not the signals
	return workflow.NewContinueAsNewError(ctx, WorkflowName, in)
}

// take empties the channel into the input. The same notice may be in it twice: only
// the first is sent.
func (in *Input) take(look workflow.ReceiveChannel) {
	for {
		var news News
		if !look.ReceiveAsync(&news) {
			return
		}
		in.Unsent = append(in.Unsent, news.Unsent...)
	}
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Registry, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Look, activity.RegisterOptions{Name: ActivityName})
}
