package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
)

// What starts a workflow is read from its file. The checks on a head do not prove it: GitHub
// skips or leaves out a check when a job that it needs was cut off, and another workflow can
// have one of the same name. The file may have changed since the run, so what iamhero did
// itself goes before it, and a job runs again only when nothing points to the label, the run
// itself included.

type startedBy int

const (
	startsUnknown  startedBy = iota // its file does not say, or cannot be read
	startsByOther                   // no label starts it, and it does not give the check of .iamhero/ci.yaml
	startsByTheOne                  // a label starts it, and it gives that check
)

type startsWith struct {
	by  startedBy
	err error // the file could not be read this time
}

// whatStarts looks at each workflow that ran for a pull request; files are those of the
// default branch, or unread is why they cannot be read. One of asked, which are the
// second runs that iamhero asked for, stays what it was then.
func whatStarts(ctx context.Context, repo Repo, runs []WorkflowRun, pr *PRState, asked []model.Rerun, files map[string][]byte, unread error) map[int64]startsWith {
	out := map[int64]startsWith{}
	for i := range runs {
		r := &runs[i]
		if _, done := out[r.Workflow]; done || r.Event != eventPullRequest {
			continue
		}
		if slices.ContainsFunc(asked, func(a model.Rerun) bool { return a.Label != "" && a.Workflow == r.Workflow }) { //nolint:gocritic // a handful
			out[r.Workflow] = startsWith{by: startsByTheOne}
			continue
		}
		if unread != nil {
			out[r.Workflow] = startsWith{err: unread}
			continue
		}
		by, err := fileSays(ctx, repo, r.Path, files[r.Path], pr)
		if err != nil {
			err = fmt.Errorf("read %s: %w", r.Path, err)
		}
		out[r.Workflow] = startsWith{by: by, err: err}
	}
	return out
}

// ofLabel are the workflows that a label starts and that can give the check, whether they ran
// here or not, and those whose second run iamhero asked for by the label. When the file of
// such a one was renamed since, the new name stands for it.
func (h *headRuns) ofLabel(files map[string][]byte, check string) (paths []string) {
	for path, body := range files {
		if w, err := prpolicy.ParseWorkflow(body); err == nil && w.Labeled && w.MayGive(check) { // GitHub cannot run a broken one either
			paths = append(paths, path)
		}
	}
	for i := range h.all {
		if r := &h.all[i]; h.starts[r.Workflow].by == startsByTheOne && !slices.Contains(paths, r.Path) && (files[r.Path] != nil || len(paths) == 0) {
			paths = append(paths, r.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

// fileSays goes by body, the file on the default branch. That no label starts it must be so at the head
// of the pull request too: the default branch may have changed after the run.
func fileSays(ctx context.Context, repo Repo, path string, body []byte, pr *PRState) (startedBy, error) {
	now, err := prpolicy.ParseWorkflow(body)
	if err != nil { // none, or GitHub could not use it either
		return startsUnknown, nil //nolint:nilerr // that is the answer
	}
	if now.Labeled && now.Gives(pr.CI.Check) {
		return startsByTheOne, nil
	}
	if now.Labeled || now.Gives(pr.CI.Check) {
		return startsUnknown, nil
	}
	if body, err = repo.WorkflowFile(ctx, path, pr.HeadSHA); err != nil {
		return startsUnknown, err
	}
	if body == nil { // it came to the default branch later than the head
		return startsByOther, nil
	}
	if own, perr := prpolicy.ParseWorkflow(body); perr != nil || own.Labeled || own.Gives(pr.CI.Check) {
		return startsUnknown, nil //nolint:nilerr // as above
	}
	return startsByOther, nil
}

// pointsToLabel: a run of the workflow has the check of the label, or began when iamhero had
// put the label on.
func (h *headRuns) pointsToLabel(workflow int64, pr *PRState, checks []Check, labelled time.Time) bool {
	if slices.ContainsFunc(checks, func(c Check) bool { //nolint:gocritic // at most MaxChecks small rows
		r := h.of(&c)
		return c.Name == pr.CI.Check && r != nil && r.Event == eventPullRequest && r.Workflow == workflow
	}) {
		return true
	}
	return !labelled.IsZero() && slices.ContainsFunc(h.all, func(r WorkflowRun) bool { //nolint:gocritic // a handful
		return r.Workflow == workflow && r.Event == eventPullRequest && !r.CreatedAt.Before(labelled.Add(-replaceSlack))
	})
}

// rulesUnclear is why the rules of the repo do not say how the checks of this head started,
// "" when they do. They may have changed since iamhero put the label on.
func (f *Facts) rulesUnclear(pr *PRState) string {
	if pr.RulesProblem != "" {
		return pr.RulesProblem
	}
	for i := range f.Reran {
		if l := f.Reran[i].Label; l != "" && l != pr.CI.Label {
			return "its second run was asked for by the label " + l + ", which " + prpolicy.CIPath + " does not name any more"
		}
	}
	if !f.labelled.IsZero() && !pr.CI.ByLabel() {
		return "a label started its checks, and " + prpolicy.CIPath + " names none any more"
	}
	return ""
}

// afterCutPR says what comes after a check that was cut off in a run for a pull request, in a
// repo where a label starts the checks. replaced: a later run is judged in its place.
func (a *Activity) afterCutPR(in Input, f *Facts, pr *PRState, run *WorkflowRun, c *Check, try, seen *model.Rerun) (next, unread *Decision, replaced bool) {
	say := func(d Decision) (next, unread *Decision, replaced bool) { return &d, nil, false }
	switch s := f.runs.starts[run.Workflow]; {
	case s.err != nil:
		return nil, unknownRun(in, try, s.err), false
	case s.by == startsByOther:
		return say(a.afterCut(c, try, seen))
	case s.by == startsUnknown:
		return say(cannotTell(pr, try, "whether the label "+pr.CI.Label+" starts its workflow "+run.Path+" is not clear: its file, on the default branch and at the head, must either start by a label and have a job "+pr.CI.Check+", or neither of both, and in the second case its runs must have no such job and be older than the label"))
	case f.runs.filesErr != nil:
		return nil, unknownRun(in, try, f.runs.filesErr), false
	case len(f.runs.label) > 1:
		return say(cannotTell(pr, try, f.runs.several(pr)))
	case f.runs.unnamed(run):
		return nil, unknownRun(in, try, errors.New("GitHub does not say for a run of "+run.Path+" that it is of this pull request alone")), false
	case f.runs.after(run) != nil:
		return nil, nil, true
	case !run.only(in.PR):
		return say(cannotTell(pr, try, "its run is of another pull request with the same head"))
	}
	return say(a.afterCutRun(f, run, try, seen))
}

// unknownRun: the check of r was cut off, and what its run is cannot be read now.
func unknownRun(in Input, r *model.Rerun, err error) *Decision {
	why := fmt.Sprintf("check %s %s, and iamhero cannot tell how often it ran: %s. Log: %s. To go on, ", r.Check, ended(r), truncate(err.Error()), r.URL)
	if errors.Is(err, ErrNoLog) { // no later look changes that
		return &Decision{Action: ActionBlock, Blocker: true, Reason: why + "give the GitHub App the permission Actions, then have its pull request looked at again"}
	}
	return cannotRead(in, why+"look at it on GitHub")
}

func cannotTell(pr *PRState, r *model.Rerun, why string) Decision {
	return Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s %s, and iamhero does not start it again: %s. Log: %s. To go on, %s", r.Check, ended(r), why, r.URL, byHand(pr.CI.Label))}
}
