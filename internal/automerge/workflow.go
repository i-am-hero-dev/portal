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
	// lookSignal asks for a look that starts after it.
	lookSignal = "look"
	// lookAgainVersion: a look asked for at the end of a workflow is done, and a
	// report that has to wait is tried again. Older workflows end there.
	lookAgainVersion = "look-again-at-the-end"
	// startWaitsVersion: the waits for the checks that a label starts have looks of their
	// own. Older workflows look at them like at any other wait.
	startWaitsVersion = "waits-for-the-start-of-checks"
	// soonWaitsVersion: what is over in seconds is looked at again within seconds, see
	// overSoon. Older workflows look at it like at any other wait.
	soonWaitsVersion = "waits-that-are-over-soon"
)

// Retry of a "wait" verdict: a pending check normally ends with its own
// check_run event (which starts a new workflow), so this loop only covers
// what no event announces: two check runs finishing in the same second. What is over in
// seconds has soonWaits. It is bounded on purpose.
const (
	waitEvery = 20 * time.Second
	waitTries = 4
	// A tier wait (another PR of the task not open yet) is looked at again
	// every ten minutes for an hour (the last look is at the 60th minute).
	tierWaitEvery  = 10 * time.Minute
	tierWaitSleeps = 6
	// A wait for the tier file normally ends with a signal in seconds. These
	// looks last until it is overdue and said on the task; after them it is
	// looked at like a tier wait.
	fileWaitSleeps = 3
	// A wait for another look is looked at for longer than such a look may take
	// (model.AutoMerge.Merging): no event says that it ended without an answer. A wait
	// for the record of the last push (pushWait) or for the newer run of a cancelled
	// check (cancelWait) shares these looks.
	mergeWaitSleeps = 7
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
	// The kinds of wait have their own budgets, so a few CI waits do not
	// shorten the hour a tier wait is given. A look asked for by a signal costs
	// nothing.
	var ciSleeps, startSleeps, labelSleeps, fileSleeps, tierSleeps, mergeSleeps, soonSleeps int
	look := workflow.GetSignalChannel(ctx, lookSignal)
	goesOn := workflow.GetVersion(ctx, lookAgainVersion, workflow.DefaultVersion, 1) >= 1
	startWaits := workflow.GetVersion(ctx, startWaitsVersion, workflow.DefaultVersion, 1) >= 1
	soon := workflow.GetVersion(ctx, soonWaitsVersion, workflow.DefaultVersion, 1) >= 1
	var others []error // of PRs that waited for this one: the workflow ends with them
	for {
		for look.ReceiveAsync(nil) { //nolint:revive // the look below covers all that came so far
		}
		if goesOn {
			res = Result{} // an answer leaves out what is empty: the PRs of the look before would stay
		}
		in.LastMerge = soonSleeps == len(soonWaits)
		if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &res); err != nil {
			if in.ConflictOnly {
				return res, fmt.Errorf("look for a conflict of PR #%d: %w", in.PR, err) // nothing is said for it
			}
			err = reportUnreadable(ctx, in, err, goesOn)
			if goesOn && look.ReceiveAsync(nil) {
				workflow.GetLogger(ctx).Warn("the PR could not be judged, it is looked at again", "pr", in.PR, "error", err)
				continue // asked for while the report waited
			}
			return res, errors.Join(append(others, fmt.Errorf("auto-merge PR #%d: %w", in.PR, err))...)
		}
		if res.Action != ActionWait {
			for i := range res.Again {
				res.Again[i].Swept = in.Swept // the sweep asked for these too, not an event of theirs
			}
			if err := runAgain(ctx, res.Again, goesOn, startWaits, soon); err != nil {
				others = append(others, err)
			}
			if !goesOn || res.Action == ActionMerge || !look.ReceiveAsync(nil) {
				return res, errors.Join(others...)
			}
			soonSleeps = 0
			continue // what kept it back ended meanwhile: a hold, a missing ok, or the setting was off
		}
		if startsAnew(&res) { // also when another look was asked for during this one
			startSleeps = 0
		}
		if look.ReceiveAsync(nil) {
			soonSleeps = 0
			continue // what the PR waited for ended during this look
		}
		every, used, most := waitEvery, &ciSleeps, waitTries-1
		switch {
		case soon && overSoon(&res):
			used, most = &soonSleeps, len(soonWaits)
			if soonSleeps < most {
				every = soonWaits[soonSleeps]
			}
		case res.Reason == mergeWait, res.Reason == pushWait, res.Reason == cancelWait, startWaits && res.Reason == ciLookWait:
			used, most = &mergeSleeps, mergeWaitSleeps
		case startWaits && waitsForRun(&res):
			used, most = &startSleeps, mergeWaitSleeps // longer than model.CIStartGrace
		case startWaits && needsGitHub(&res): // a short failure first, then a rate limit, which lasts up to an hour
			used, most = &labelSleeps, mergeWaitSleeps+tierWaitSleeps
			if labelSleeps >= mergeWaitSleeps {
				every = tierWaitEvery
			}
			in.LastTry = labelSleeps == most-1
		case waitsForFile(&res) && fileSleeps < fileWaitSleeps:
			used, most = &fileSleeps, fileWaitSleeps
		case waitsForFile(&res), strings.HasPrefix(res.Reason, tasktier.WaitPrefix):
			// Another PR of the task may open late, with no event this workflow
			// can see, and a signal can be missed: look again on a slow timer.
			every, used, most = tierWaitEvery, &tierSleeps, tierWaitSleeps
		}
		if in.Short && used != &soonSleeps && used != &mergeSleeps {
			return res, errors.Join(others...) // the next pass looks again
		}
		if *used >= most {
			return res, errors.Join(others...)
		}
		signalled, err := workflow.AwaitWithTimeout(ctx, every, func() bool { return look.Len() > 0 })
		if err != nil {
			return res, fmt.Errorf("auto-merge wait: %w", err)
		}
		if signalled { // something changed: what is over soon begins anew
			soonSleeps = 0
		} else {
			*used++
		}
	}
}

// startsAnew: the time that a run has to show up begins with this look, so the looks
// for it are counted from here. A label is put on at most a few times, see startLocked.
func startsAnew(res *Result) bool {
	return res.Action == ActionWait && (res.Reason == ciPutWait || res.Reason == labelWait || res.Reason == rerunPutWait || res.Reason == buildAskedWait)
}

// needsGitHub: GitHub failed at something that no event brings back.
func needsGitHub(res *Result) bool {
	return res.Reason == labelWait || res.Reason == rerunBusy || res.Reason == logWait || res.Reason == runsWait
}

// waitsForRun: GitHub was asked for a run and has not shown it. No event says that none
// comes. A workflow from before the second runs has no such answer in its history.
func waitsForRun(res *Result) bool {
	switch res.Reason {
	case ciPutWait, ciStartWait, rerunPutWait, rerunWait, nextRunWait, buildAskedWait:
		return true
	}
	return false
}

// waitsForFile: the PR waits for the repo's tier file.
func waitsForFile(res *Result) bool {
	return res.Action == ActionWait && strings.HasPrefix(res.Reason, tasktier.FileWaitPrefix)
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
