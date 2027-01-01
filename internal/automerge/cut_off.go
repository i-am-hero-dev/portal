package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"iamhero.dev/internal/delivery/model"
)

// A check that a time limit or a cancel cut off says nothing about the code, so it sends
// no task back: it runs once more. GitHub gives a step that hit its limit the conclusion
// "failure", like a failed test; only the log of the job tells them apart.

const (
	// logGrace is how long after its end the log of a job that was cancelled or timed out
	// is waited for: one that never began has none. For a "failure" a missing log says
	// nothing, however late it is.
	logGrace = time.Minute
	// logRead ends the read of the logs before the activity is over.
	logRead = 30 * time.Second
	maxLog  = 64 << 20
	// logWait: no event says that GitHub gives the log now, so the workflow looks again.
	logWait = "the log of a red check cannot be read yet"
)

// red: it ended without success and is no other state that is only not green.
func (c *Check) red() bool {
	return c.Status == "completed" && slices.Contains(failing, c.Conclusion)
}

// counted leaves out the checks that say nothing any more.
func (f *Facts) counted(pr *PRState, checks []Check) []Check {
	return f.withoutBuiltAgain(f.withoutReplaced(pr, f.withoutReran(pr.withoutSkippedCI(checks))))
}

// withoutReran leaves out a check that was cut off when its second run is there.
func (f *Facts) withoutReran(checks []Check) []Check {
	return slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { //nolint:gocritic // at most MaxChecks small rows
		return slices.ContainsFunc(f.Reran, func(r model.Rerun) bool { //nolint:gocritic // a handful
			return c.of(&r) && r.Is(c.ID, c.StartedAt) && secondRun(&r, checks)
		})
	})
}

// of: c is a run of the check that r is about.
func (c *Check) of(r *model.Rerun) bool {
	return r.Label == "" && c.Name == r.Check && c.Suite == r.Suite && c.AppID == GitHubActionsAppID
}

// secondRun: the job ran again, so a later run of the check is listed. GitHub counts the
// ids up.
func secondRun(r *model.Rerun, checks []Check) bool {
	return slices.ContainsFunc(checks, func(n Check) bool { //nolint:gocritic // as above
		return n.of(r) && n.ID > r.Job && !r.Is(n.ID, n.StartedAt)
	})
}

// rerunsOf are the second runs that iamhero asked for on the head.
func rerunsOf(rec *model.Delivery, in Input) (out []model.Rerun) {
	for i := range rec.Reruns {
		if r := &rec.Reruns[i]; r.Repo == in.Repo && r.Number == in.PR && r.SHA == in.SHA {
			out = append(out, *r)
		}
	}
	return out
}

// judgeRed looks closer at a head with a red check. One red check with a fault of the
// code, or one that iamhero cannot tell, keeps the verdict and is the one that is named.
func (a *Activity) judgeRed(ctx context.Context, repo Repo, in Input, rec *model.Delivery, f *Facts, pr *PRState, checks []Check, d Decision) Decision {
	if d.Action != ActionFail || d.Conflict {
		return d
	}
	ctx, cancel := context.WithTimeout(ctx, logRead) // for all logs together
	defer cancel()
	checks = f.counted(pr, checks)
	var next []Decision
	var fault, unread *Decision
	var replaced []*WorkflowRun
	var pending []string
	for i := range checks {
		c := &checks[i]
		if c.Status != "completed" {
			pending = append(pending, c.Name)
		}
		if !c.red() {
			continue
		}
		run := f.runs.of(c)
		forPR := pr.CI.ByLabel() && run != nil && run.Event == eventPullRequest
		want := model.Rerun{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Check: c.Name, Suite: c.Suite, Job: c.ID, Started: c.StartedAt, URL: c.URL}
		if forPR && f.runs.starts[run.Workflow].by == startsByTheOne {
			want.Label, want.Workflow, want.Run = pr.CI.Label, run.Workflow, run.ID
		}
		seen := (&model.Delivery{Reruns: f.Reran}).RerunOf(&want) // also of another task of the pull request
		why, step, again := "", "", false
		if seen != nil && seen.Is(c.ID, c.StartedAt) {
			why, step, again = seen.Why, seen.Step, true // its log was read before
		} else {
			var err error
			if why, step, again, err = a.cutOff(ctx, repo, c); err != nil {
				unread = cannotRead(in, fmt.Sprintf("check %s is red, and its log cannot be read, so iamhero cannot tell a failed test from a run that was cut off: %s. Log: %s", c.Name, truncate(err.Error()), c.URL))
				continue
			}
		}
		// A broken setup runs again only for the check that the label starts.
		if step != "" && (!pr.CI.ByLabel() || c.Name != pr.CI.Check) {
			again = false
		}
		if !again {
			at := int64(0)
			if f.trusts(c.AppID) {
				at = c.ID
			}
			if c.Name == d.Check {
				d.run = at
				return d
			}
			if fault == nil {
				fault = &Decision{Action: ActionFail, Check: c.Name, Reason: "check " + c.Name + " " + c.Conclusion, run: at}
			}
			continue
		}
		want.Why, want.Step = why, step
		switch {
		case f.rulesUnclear(pr) != "":
			next = append(next, Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s %s, and iamhero does not start it again, for it cannot tell what starts it: %s. Log: %s. To go on, correct that file and have the pull request looked at again, or push a commit", c.Name, ended(&want), truncate(f.rulesUnclear(pr)), c.URL)})
		case pr.CI.ByLabel() && f.runs.err != nil:
			unread = unknownRun(in, &want, f.runs.err)
		case pr.CI.ByLabel() && run == nil:
			unread = unknownRun(in, &want, errRunUnlisted)
		case step != "" && (!forPR || f.runs.starts[run.Workflow].by == startsByOther): // no label starts it
			fault = a.brokenByChange(f, c, d, fault)
		case !forPR:
			next = append(next, a.afterCut(c, &want, seen))
		default:
			then, unknown, later := a.afterCutPR(in, f, pr, run, c, &want, seen)
			if unknown != nil {
				unread = unknown
			}
			switch {
			case then == nil:
			case then.Action == ActionFail: // the setup broke twice where the change can break it
				if f.trusts(c.AppID) {
					then.run = c.ID
				}
				return *then
			default:
				next = append(next, *then)
			}
			if later {
				replaced = append(replaced, run)
			}
		}
	}
	if fault != nil {
		return *fault
	}
	if unread != nil {
		return *unread
	}
	for _, act := range []Action{ActionBlock, ActionRerun, ActionWait} {
		i := slices.IndexFunc(next, func(n Decision) bool { return n.Action == act }) //nolint:gocritic // a handful
		if i < 0 {
			continue
		}
		if act == ActionRerun && len(pending) > 0 { // GitHub runs no job again while its run goes on
			return Decision{Action: ActionWait, Reason: stillRun(pending)}
		}
		return next[i]
	}
	if len(replaced) > 0 {
		return f.withoutRuns(pr, checks, replaced)
	}
	return d
}

// brokenByChange keeps the fault that is named, c's when there is none yet.
func (a *Activity) brokenByChange(f *Facts, c *Check, d Decision, fault *Decision) *Decision {
	at := int64(0)
	if f.trusts(c.AppID) {
		at = c.ID
	}
	if fault != nil && c.Name != d.Check {
		return fault
	}
	return &Decision{Action: ActionFail, Check: c.Name, Reason: "check " + c.Name + " " + c.Conclusion, run: at}
}

// cannotRead waits for GitHub, and leaves it to a person at the last look.
func cannotRead(in Input, why string) *Decision {
	if in.LastTry {
		return &Decision{Action: ActionBlock, Blocker: true, Reason: why}
	}
	return &Decision{Action: ActionWait, Reason: logWait}
}

// afterCut says what comes after a check that was cut off: its second run try, the wait for
// it, or, when that did not help, a person. seen is what was asked for before.
// The caller takes an ActionFail of it as a fault of the change.
func (a *Activity) afterCut(c *Check, try, seen *model.Rerun) Decision {
	var early error
	if seen != nil {
		early = seen.Due(a.now())
	}
	switch {
	case seen == nil:
	case !seen.Is(c.ID, c.StartedAt):
		return twice(try, seen)
	case errors.Is(early, model.ErrAskedJustNow):
		return Decision{Action: ActionWait, Reason: rerunWait}
	case early != nil:
		return notStarted(try)
	}
	return Decision{Action: ActionRerun, Rerun: try, seen: seen}
}

func cutTwice(r *model.Rerun) Decision {
	if r.Label != "" { // of two jobs perhaps only the other one ran twice
		return Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s was cut off before it had a result (%s), and the workflow that the label %s starts has had its second run. No test failed. Log: %s. Find out why it does not end, then %s", r.Check, r.Why, r.Label, r.URL, byHand(r.Label))}
	}
	return Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s was cut off twice before it had a result, and no test failed: %s. Log: %s. Find out why it does not end, then %s", r.Check, r.Why, r.URL, byHand(r.Label))}
}

func notStarted(r *model.Rerun) Decision {
	return Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s %s, and its second run did not start. Log: %s. To go on, %s", r.Check, ended(r), r.URL, byHand(r.Label))}
}
