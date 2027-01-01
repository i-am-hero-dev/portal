package automerge

import (
	"errors"
	"strings"
)

// The check that the label starts is known by its name, and another workflow can have a
// check of the same name: one that runs on every push, on a schedule, or for another label.
// Such a check says nothing of the run the label started, so it neither stands in for that
// run nor keeps the label from being put on. A check of GitHub Actions counts only when its
// run is for this pull request alone and of the one workflow in the repo that a label starts
// and that gives the check; one of another app counts by its name, as nothing more can be read of it. Only
// a green one is looked at: judgeChecks has judged a red or a running one, and a skipped one
// is left out before.

// runsWait: the runs of the head or a workflow file cannot be read now; no event brings the
// next look, so the workflow looks again.
const runsWait = "which run the check of the label is of cannot be told yet"

// labelCheck judges the head by the check that the label starts. done false: it counts, go
// on with the other rules.
func (f *Facts) labelCheck(pr *PRState, checks []Check) (d Decision, done bool) {
	otherApp, ours, unlisted, unnamed := false, false, false, false
	var unread error
	unclear := ""
	for i := range checks {
		c := &checks[i]
		if c.Name != pr.CI.Check || !f.trusts(c.AppID) || c.Status != "completed" || c.Conclusion != "success" {
			continue
		}
		if c.AppID != GitHubActionsAppID {
			otherApp = true
			continue
		}
		if f.runs.err != nil {
			unread = f.runs.err
			continue
		}
		run := f.runs.of(c)
		switch {
		case run == nil:
			unlisted = true // GitHub lists a check before its run, or it came after the runs were read
			continue
		case run.Event != eventPullRequest || !run.only(f.Number) && !run.maybe(f.Number):
			continue // a push, a schedule, or another pull request with the same head
		}
		switch s := f.runs.starts[run.Workflow]; {
		case s.err != nil:
			unread = s.err
		case s.by == startsUnknown:
			unclear = run.Path
		case s.by == startsByOther:
		case f.runs.filesErr != nil:
			unread = f.runs.filesErr
		case run.only(f.Number):
			ours = true
		default:
			unnamed = true
		}
	}
	check, label := pr.CI.Check, pr.CI.Label
	const again = ". Look at the pull request on GitHub, then have it looked at again"
	switch {
	case (ours || unnamed) && len(f.runs.label) > 1:
		return f.block(f.runs.several(pr) + ", then have the pull request looked at again"), true
	case ours || otherApp:
		return Decision{}, false
	case errors.Is(unread, ErrNoLog):
		return f.block("iamhero cannot read the runs of GitHub Actions to tell which workflow check " + check + " is of. Give the GitHub App the permission Actions, then have the pull request looked at again"), true
	case unread != nil:
		return f.unreadable("which workflow check " + check + " is of cannot be read: " + truncate(unread.Error()) + again), true
	case unlisted:
		return f.unreadable("GitHub lists check " + check + " but not the run that it is of" + again), true
	case unnamed:
		return f.unreadable("GitHub does not say that the run of check " + check + " is of this pull request alone, so it can have tested the merge of another one with the same head. Close other pull requests of this branch, then push a commit"), true
	case unclear != "":
		return f.block("whether the label " + label + " starts the workflow " + unclear + " is not clear, and it has a check " + check + ": its file, on the default branch and at the head, must start by a label and have a job of that name, or neither. Fix the file, or give the check of another workflow another name; to go on with this head, " + byHand(label)), true
	}
	return beforeCI(pr), true
}

// several says that more than one workflow can be that of the label. One that did not run
// here counts too: the green check can be of a workflow that another label starts.
func (h *headRuns) several(pr *PRState) string {
	return "labels start several workflows with a check " + pr.CI.Check + " (" + strings.Join(h.label, ", ") + "), so iamhero cannot tell which is that of the label " + pr.CI.Label + ". Give the check of the others another name"
}

func (f *Facts) block(why string) Decision {
	return Decision{Action: ActionBlock, Blocker: true, Reason: why}
}

// unreadable waits for the next look, and at the last one tells the task.
func (f *Facts) unreadable(why string) Decision {
	if f.LastTry {
		return f.block(why)
	}
	return Decision{Action: ActionWait, Reason: runsWait}
}
