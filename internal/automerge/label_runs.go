package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"iamhero.dev/internal/delivery/model"
)

// headRuns are the runs of GitHub Actions on the head of a pull request. They say how often
// a check was tried and what for; its name does not, for another workflow can have one of
// the same name. What they do not say is not known: it neither starts a run nor lets one
// check stand in for another.
type headRuns struct {
	pr     int
	all    []WorkflowRun
	err    error                // why they cannot be read
	starts map[int64]startsWith // by workflow, of those that ran for a pull request
	// label are the paths of all workflows that can be that of the label, also of those that
	// did not run here; filesErr is why they are not known.
	label    []string
	filesErr error
}

// nextRunWait: a later run is there and not over. Its checks may not be listed yet.
const nextRunWait = "a check was cut off, and its next run goes on"

// errRunUnlisted: GitHub lists a check some seconds before the run that it is of.
var errRunUnlisted = errors.New("GitHub does not list the run of a check yet")

const eventPullRequest = "pull_request"

// merges: r tests the merge of a pull request. In a skipped run no job ran, as for a label
// that does not start the checks.
func (r *WorkflowRun) merges() bool {
	return r.Event == eventPullRequest && r.Conclusion != "skipped"
}

func (r *WorkflowRun) names(pr int) bool {
	return slices.Contains(r.PullRequests, PRNumber{Number: pr})
}

// only: r tests the merge of this pull request. The head can be that of another one too, with
// another base.
func (r *WorkflowRun) only(pr int) bool {
	return r.merges() && len(r.PullRequests) == 1 && r.names(pr)
}

// maybe: GitHub names no pull request for r, or this one among others.
func (r *WorkflowRun) maybe(pr int) bool {
	return r.merges() && !r.only(pr) && (len(r.PullRequests) == 0 || r.names(pr))
}

// second: r came after the run that try is about, or is that one run again, for this pull
// request or perhaps for it.
func (r *WorkflowRun) second(try *model.Rerun) bool {
	return r.Workflow == try.Workflow && (r.only(try.Number) || r.maybe(try.Number)) && (r.ID > try.Run || r.ID == try.Run && r.Attempt > 1)
}

// other: r is no first run of try's workflow, for this pull request or perhaps for it. An
// earlier one counts too: GitHub may list it late.
func (r *WorkflowRun) other(try *model.Rerun) bool {
	return r.Workflow == try.Workflow && (r.only(try.Number) || r.maybe(try.Number)) && (r.ID != try.Run || r.Attempt > 1)
}

// runsOfHead reads them when a check is red, or when a check of GitHub Actions has the name
// of the label's check: only its run says whether the label started it.
func runsOfHead(ctx context.Context, repo Repo, pr *PRState, checks []Check, f *Facts) (h headRuns) {
	h.pr = f.Number
	if pr.CI.ByLabel() && slices.ContainsFunc(checks, func(c Check) bool { //nolint:gocritic // at most MaxChecks small rows
		return c.AppID == GitHubActionsAppID && (c.red() || c.Name == pr.CI.Check && c.Status == "completed" && c.Conclusion == "success")
	}) || len(f.Built) > 0 {
		if h.all, h.err = repo.WorkflowRuns(ctx, pr.HeadSHA); h.err == nil {
			var files map[string][]byte
			if files, h.filesErr = repo.Workflows(ctx); h.filesErr != nil {
				h.filesErr = fmt.Errorf("the workflow files: %w", h.filesErr)
			}
			h.starts = whatStarts(ctx, repo, h.all, pr, f.Reran, files, h.filesErr)
			h.label = h.ofLabel(files, pr.CI.Check)
			for id, s := range h.starts {
				if s.by == startsByOther && h.pointsToLabel(id, pr, checks, f.labelled) {
					h.starts[id] = startsWith{by: startsUnknown}
				}
			}
		}
	}
	return h
}

// of is the run that the check is a job of, nil when it is not known.
func (h *headRuns) of(c *Check) *WorkflowRun {
	i := slices.IndexFunc(h.all, func(r WorkflowRun) bool { return r.Suite == c.Suite && c.AppID == GitHubActionsAppID }) //nolint:gocritic // a handful
	if h.err != nil || i < 0 {
		return nil
	}
	return &h.all[i]
}

// after is the newest run of the same workflow for the pull request, nil when none came
// after run.
func (h *headRuns) after(run *WorkflowRun) *WorkflowRun {
	newest := run
	for i := range h.all {
		if r := &h.all[i]; r.Workflow == run.Workflow && r.only(h.pr) && r.ID > newest.ID {
			newest = r
		}
	}
	if newest == run {
		return nil
	}
	return newest
}

// tries is how often the workflow of run ran for the pull request on the head.
func (h *headRuns) tries(run *WorkflowRun) (n int) {
	for i := range h.all {
		if r := &h.all[i]; r.Workflow == run.Workflow && r.only(h.pr) {
			n += max(1, r.Attempt)
		}
	}
	return n
}

// started: the second run that r asked for is there.
func (h *headRuns) started(r *model.Rerun) bool {
	return r.Label != "" && slices.ContainsFunc(h.all, func(n WorkflowRun) bool { return n.only(h.pr) && n.second(r) }) //nolint:gocritic // a handful
}

// sameWorkflow: the check n can take the place of c. When a label starts the checks, both
// must be known to be of one workflow and of runs for the same thing. A check of the
// workflow that the label starts is left to judgeRed, which looks at the whole next run.
func (f *Facts) sameWorkflow(pr *PRState, c, n *Check) bool {
	if !pr.CI.ByLabel() && f.rulesUnclear(pr) == "" || c.AppID != GitHubActionsAppID {
		return true
	}
	old, next := f.runs.of(c), f.runs.of(n)
	if old == nil || next == nil || old.Workflow != next.Workflow || old.Event != next.Event {
		return false
	}
	return next.Event != eventPullRequest || next.only(f.runs.pr) && f.runs.starts[next.Workflow].by == startsByOther
}

// unnamed: a run of the same workflow may be for this pull request, or not.
func (h *headRuns) unnamed(run *WorkflowRun) bool {
	return slices.ContainsFunc(h.all, func(r WorkflowRun) bool { return r.Workflow == run.Workflow && r.maybe(h.pr) }) //nolint:gocritic // a handful
}

// afterCutRun is afterCut for a check of the newest run that the label started. A label
// that may be on is not put on again, also when it is off now: its run can be late, and
// that would be a third one.
func (a *Activity) afterCutRun(f *Facts, run *WorkflowRun, try, seen *model.Rerun) Decision {
	switch {
	case run.Status != "completed": // a person has another job of it run again
		return Decision{Action: ActionWait, Reason: nextRunWait}
	case f.runs.tries(run)-f.handRuns(run) > 1:
		return twice(try, seen)
	case seen == nil:
		return Decision{Action: ActionRerun, Rerun: try}
	case a.now().Before(seen.At.Add(model.CIStartGrace)):
		return Decision{Action: ActionWait, Reason: rerunWait}
	}
	return notStarted(try)
}

// withoutRuns judges the head without the runs old, which were only cut off: a later one of
// the same workflow is there. That one must have the check of the label, for one of the
// same name in another workflow says nothing of it.
func (f *Facts) withoutRuns(pr *PRState, checks []Check, old []*WorkflowRun) Decision {
	for _, r := range old {
		next := f.runs.after(r)
		if next.Status != "completed" {
			return Decision{Action: ActionWait, Reason: nextRunWait}
		}
		if !slices.ContainsFunc(checks, func(c Check) bool { return c.Name == pr.CI.Check && f.runs.of(&c) == next }) { //nolint:gocritic // at most MaxChecks small rows
			return Decision{Action: ActionBlock, Reason: "the last run that the label " + pr.CI.Label + " started has no check " + pr.CI.Check + ". Find out why, then " + byHand(pr.CI.Label)}
		}
	}
	checks = slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { return slices.Contains(old, f.runs.of(&c)) }) //nolint:gocritic // as above
	return EvaluateRemote(f, pr, checks, len(checks))
}
