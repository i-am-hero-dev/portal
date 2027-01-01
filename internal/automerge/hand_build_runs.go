package automerge

import (
	"context"
	"fmt"
	"slices"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
)

// buildToReplace is the newest run of the label's workflow on the head, or why no other
// may be started now.
func (a *Activity) buildToReplace(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, all []model.Delivery, ci prpolicy.CI) (run WorkflowRun, why string, err error) {
	ok, err := a.Reviews.Approved(ctx, t, in.Repo, in.SHA)
	if err != nil {
		return run, "", fmt.Errorf("read the ok of the head: %w", err)
	}
	if !ok {
		return run, "the commit had no ok of a review then", nil
	}
	checks, _, err := repo.CheckRuns(ctx, in.SHA)
	if err != nil {
		return run, "", unreadable("read checks before a build", err)
	}
	runs, err := repo.WorkflowRuns(ctx, in.SHA)
	if err != nil {
		return run, "", unreadable("read the runs before a build", err)
	}
	var workflows []int64
	for i := range runs {
		r := &runs[i]
		if r.only(in.PR) && slices.ContainsFunc(checks, func(c Check) bool { return c.Name == ci.Check && c.Suite == r.Suite && c.AppID == GitHubActionsAppID }) { //nolint:gocritic // small rows
			workflows = append(workflows, r.Workflow)
		}
	}
	for i := range runs {
		r := &runs[i]
		if !slices.Contains(workflows, r.Workflow) || !r.only(in.PR) {
			continue
		}
		if r.Status != "completed" {
			return run, "another build was already queued or running", nil
		}
		if r.ID > run.ID {
			run = *r
		}
	}
	switch {
	case a.ownRunComes(all, in, runs):
		return run, "iamhero was already starting a build of this commit", nil
	case run.ID == 0:
		return run, "GitHub listed no run of check " + ci.Check + " for this pull request", nil
	case run.Conclusion == "success":
		return run, "the newest build was already green", nil
	case !slices.Contains([]string{"failure", "cancelled", "timed_out"}, run.Conclusion):
		return run, "the newest build ended " + run.Conclusion, nil
	}
	return run, "", nil
}

func runURL(repo string, id int64) string {
	return fmt.Sprintf("https://github.com/%s/actions/runs/%d", repo, id)
}

func buildKey(b *model.HandBuild, what string) string {
	return "build:" + b.ID.Hex() + ":" + what
}

// ownRunComes: a second run that iamhero asked for on the head is not listed yet.
func (a *Activity) ownRunComes(all []model.Delivery, in Input, runs []WorkflowRun) bool {
	for i := range all {
		for _, r := range rerunsOf(&all[i], in) { //nolint:gocritic // a handful
			if a.now().Before(r.At.Add(model.CIStartGrace)) && !slices.ContainsFunc(runs, func(n WorkflowRun) bool { return n.second(&r) }) { //nolint:gocritic // as above
				return true
			}
		}
	}
	return false
}

// handRunComes: a build that the owner asked for of the workflow of try is not listed yet.
func (a *Activity) handRunComes(all []model.Delivery, in Input, try *model.Rerun, runs []WorkflowRun) bool {
	return slices.ContainsFunc(startedBuilds(all, in), func(b model.HandBuild) bool { //nolint:gocritic // a handful
		return b.Workflow == try.Workflow && (a.now().Before(b.ListedBy()) || b.State == model.BuildRunning && b.Followed(a.now())) &&
			!slices.ContainsFunc(runs, func(n WorkflowRun) bool { return n.Workflow == b.Workflow && n.only(in.PR) && n.ID > b.Run }) //nolint:gocritic // as above
	})
}

// ownRun is the run of b: the one seen first, and at the first look the earliest after the
// one that it replaces. nil = not listed.
func (h *headRuns) ownRun(b *model.HandBuild) (own *WorkflowRun) {
	for i := range h.all {
		r := &h.all[i]
		switch {
		case r.Workflow != b.Workflow || !r.only(h.pr) || r.ID <= b.Run:
		// Of an earlier label: a request that was given back may get its run late.
		case !r.CreatedAt.IsZero() && r.CreatedAt.Before(b.StartedAt.Add(-clockSkew)):
		case b.NewRun != 0 && r.ID != b.NewRun:
		case own == nil || r.ID < own.ID:
			own = r
		}
	}
	return own
}

// replaced: a build that the owner asked for took the place of r.
func replaced(built []model.HandBuild, r *WorkflowRun) bool {
	return slices.ContainsFunc(built, func(b model.HandBuild) bool { return r.Workflow == b.Workflow && r.ID <= b.Run }) //nolint:gocritic // a handful
}

// handRuns is how many of the runs on the head the owner asked for. iamhero's own second run
// is counted without them.
func (f *Facts) handRuns(run *WorkflowRun) (n int) {
	for i := range f.Built {
		b := &f.Built[i]
		if b.Workflow == run.Workflow && f.runs.after(&WorkflowRun{ID: b.Run, Workflow: b.Workflow}) != nil {
			n++
		}
	}
	return n
}
