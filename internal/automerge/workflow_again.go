package automerge

import (
	"errors"
	"fmt"
	"time"

	"go.temporal.io/sdk/workflow"
)

// refusedWait: GitHub refused the merge of a head that was found clean, mostly because
// main moved on in between.
const refusedWait = "GitHub refused the merge just now, it is judged again"

// soonWaits are the times before the looks at something that is over in seconds.
var soonWaits = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second}

// overSoon: the look was overtaken by a change, or GitHub computes. No event tells when
// that is over.
func overSoon(res *Result) bool {
	switch res.Reason {
	case refusedWait, movedWait, mergeableWait:
		return res.Action == ActionWait
	}
	return false
}

// reportUnreadable: when err is a GitHub read failure after the retries, say
// so on the task (tier gates on). A report that has to wait is tried again, each
// time from a fresh look at the record and GitHub. Any other error is returned
// untouched. Without goesOn, in an older workflow, the report has one try.
func reportUnreadable(ctx workflow.Context, in Input, err error, goesOn bool) error {
	if !IsUnreadable(err) {
		return err
	}
	ferr := workflow.ExecuteActivity(ctx, UnreadableActivity, in, err.Error()).Get(ctx, nil)
	for range mergeWaitSleeps {
		if !goesOn || !reportWaits(ferr) {
			break
		}
		if serr := workflow.Sleep(ctx, waitEvery); serr != nil {
			return errors.Join(err, serr)
		}
		ferr = workflow.ExecuteActivity(ctx, UnreadableActivity, in, err.Error()).Get(ctx, nil)
	}
	if ferr != nil {
		return fmt.Errorf("%w (and reporting it failed: %v)", err, ferr)
	}
	return err
}

// runAgain judges the PRs that waited for the one just settled. Each runs
// once (a few times while it waits for the tier file, for another look or for what is over
// in seconds, each kind of wait with its own budget) and independently: a failure of one is reported like
// any unreadable PR and the rest still run; the errors are joined at the end. What they say
// about their own waiting PRs is ignored, so it cannot loop.
func runAgain(ctx workflow.Context, again []Input, goesOn, startWaits, soon bool) error {
	var errs []error
	for _, in := range again {
		fileLeft, mergeLeft, labelLeft, startLeft, soonLeft := fileWaitSleeps, mergeWaitSleeps, mergeWaitSleeps, mergeWaitSleeps, len(soonWaits)
		for {
			var res Result
			in.LastTry, in.LastMerge = labelLeft == 0, soonLeft == 0
			if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &res); err != nil {
				errs = append(errs, fmt.Errorf("auto-merge PR #%d (waiting for another PR): %w", in.PR, reportUnreadable(ctx, in, err, goesOn)))
				break
			}
			if startsAnew(&res) {
				startLeft = mergeWaitSleeps
			}
			every, left := waitEvery, new(int) // none for any other answer
			switch {
			case soon && overSoon(&res):
				if left = &soonLeft; soonLeft > 0 {
					every = soonWaits[len(soonWaits)-soonLeft]
				}
			case waitsForFile(&res):
				left = &fileLeft
			case goesOn && res.Action == ActionWait && (res.Reason == mergeWait || res.Reason == pushWait || res.Reason == cancelWait || startWaits && res.Reason == ciLookWait):
				left = &mergeLeft
			case startWaits && res.Action == ActionWait && needsGitHub(&res):
				left = &labelLeft
			case startWaits && res.Action == ActionWait && waitsForRun(&res):
				left = &startLeft
			}
			if *left == 0 {
				break
			}
			*left--
			if err := workflow.Sleep(ctx, every); err != nil {
				return errors.Join(append(errs, err)...)
			}
		}
	}
	return errors.Join(errs...)
}
