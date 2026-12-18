package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/tasktier"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "automerge.pr"
	ActivityName = "automerge.check_and_merge"
	// UnreadableActivity records a PR that could not be read after the retries.
	UnreadableActivity = "automerge.report_unreadable"
)

// Retry of a "wait" verdict: a pending check normally ends with its own
// check_run event (which starts a new workflow), so this loop only covers
// what no event announces: GitHub still computing mergeable_state, and two
// check runs finishing in the same second. It is bounded on purpose.
const (
	waitEvery = 20 * time.Second
	waitTries = 4
	// A tier wait (another PR of the task not open yet) is looked at again
	// every ten minutes for an hour (the last look is at the 60th minute).
	tierWaitEvery  = 10 * time.Minute
	tierWaitSleeps = 6
)

// Workflow runs the activity until it says anything but wait. One workflow
// per (task, PR, head sha): the id is made by the Starter, so a redelivered
// webhook joins the running one.
func Workflow(ctx workflow.Context, in Input) (Result, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	var res Result
	// The two kinds of wait have their own budgets, so a few CI waits do not
	// shorten the hour a tier wait is given.
	ciSleeps, tierSleeps := 0, 0
	for {
		if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &res); err != nil {
			return res, fmt.Errorf("auto-merge PR #%d: %w", in.PR, reportUnreadable(ctx, in, err))
		}
		if res.Action != ActionWait {
			return res, runAgain(ctx, res.Again)
		}
		every := waitEvery
		if strings.HasPrefix(res.Reason, tasktier.WaitPrefix) {
			// Waiting for another PR of the task: that PR may open late, with
			// no event this workflow can see, so look again on a slow timer.
			if tierSleeps >= tierWaitSleeps {
				return res, nil
			}
			tierSleeps++
			every = tierWaitEvery
		} else {
			if ciSleeps >= waitTries-1 {
				return res, nil
			}
			ciSleeps++
		}
		if err := workflow.Sleep(ctx, every); err != nil {
			return res, fmt.Errorf("auto-merge wait: %w", err)
		}
	}
}

// reportUnreadable: when err is a GitHub read failure after the retries, say
// so on the task (tier gates on). Any other error is returned untouched.
func reportUnreadable(ctx workflow.Context, in Input, err error) error {
	if !IsUnreadable(err) {
		return err
	}
	if ferr := workflow.ExecuteActivity(ctx, UnreadableActivity, in, err.Error()).Get(ctx, nil); ferr != nil {
		return fmt.Errorf("%w (and reporting it failed: %v)", err, ferr)
	}
	return err
}

// runAgain judges the PRs that waited for the one just settled. Each runs
// once and independently: a failure of one is reported like any unreadable
// PR and the rest still run; the errors are joined at the end. What they say
// about their own waiting PRs is ignored, so it cannot loop.
func runAgain(ctx workflow.Context, again []Input) error {
	var errs []error
	for _, in := range again {
		var res Result
		if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &res); err != nil {
			errs = append(errs, fmt.Errorf("auto-merge PR #%d (waiting for another PR): %w", in.PR, reportUnreadable(ctx, in, err)))
		}
	}
	return errors.Join(errs...)
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
		return a.Run(ctx, in)
	}, activityOptions())
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input, why string) error {
		return a.ReportUnreadable(ctx, in, why)
	}, activity.RegisterOptions{Name: UnreadableActivity})
}

// activityOptions names the activity (also used by tests).
func activityOptions() activity.RegisterOptions {
	return activity.RegisterOptions{Name: ActivityName}
}
