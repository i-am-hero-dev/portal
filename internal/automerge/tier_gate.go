package automerge

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/taskkey"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// tierGate applies the tier gate to a decision the other rules reached. It
// can only make a merge stricter: a merge becomes a block (the tier holds it)
// or a wait (a repo of the task has no PR yet, or the tier file is about to be
// read); a block stays a block. With no gate wired or the project's switch off, d comes back untouched.
func (a *Activity) tierGate(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, f *Facts, pr *PRState, d Decision) (Decision, error) {
	if a.Tiers == nil || (d.Action != ActionMerge && d.Action != ActionBlock) {
		return d, nil
	}
	on, err := a.Tiers.GatesOn(ctx, t)
	if err != nil {
		return d, fmt.Errorf("read tier gates: %w", err)
	}
	if !on {
		return d, nil
	}
	if d.Action == ActionBlock {
		return a.tierNoteBlock(ctx, t, pr, d)
	}
	diff, wait := a.taskDiff(ctx, in, t, rec, f, pr)
	if wait != "" {
		return Decision{Action: ActionWait, Reason: wait}, nil
	}
	v, err := a.Tiers.JudgeMerge(ctx, t, diff)
	if err != nil {
		return d, fmt.Errorf("judge tier: %w", err)
	}
	if v.Wait != "" {
		return Decision{Action: ActionWait, Reason: v.Wait, Quiet: !v.Overdue}, nil
	}
	if v.Hold != "" {
		return Decision{Action: ActionBlock, Reason: v.Hold}, nil
	}
	if d.Session == "" {
		d.Session = v.Session
	}
	d.tierOn, d.tierChecks = true, v.Checks
	return d, nil
}

// tierNoteBlock: a PR already blocked because its files could not all be
// listed has no readable diff, so the actual tier is unavailable. Say so on
// the same comment and record it; any other block is left as it is.
func (a *Activity) tierNoteBlock(ctx context.Context, t *taskmodel.Task, pr *PRState, d Decision) (Decision, error) {
	if !listingFailed(pr) {
		return d, nil
	}
	if _, err := a.Tiers.JudgeMerge(ctx, t, tasktier.Diff{Unavailable: d.Reason}); err != nil {
		return d, fmt.Errorf("record unavailable tier: %w", err)
	}
	d.Reason += "; " + tasktier.UnavailableMark
	return d, nil
}

// listingFailed: the PR's file list is not the whole diff.
func listingFailed(pr *PRState) bool {
	return pr.ChangedFiles > MaxPRFiles || pr.ListingIncomplete()
}

// taskDiff reads the diff of the whole task: this PR plus every other PR the
// task has, from the runs that opened them and from the delivery record, so a
// task spread over several repos is judged as one. A repo counts as covered
// only by a PR that is open or merged on GitHub now, so an abandoned PR cannot
// stand in for a branch that was pushed again without one: wait is set when a
// repo of the task's branch has no live PR, because judging a part could merge
// the first PR before the second is known to be a contract change. Abandoned
// PRs (closed without a merge) add no files.
func (a *Activity) taskDiff(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, f *Facts, pr *PRState) (d tasktier.Diff, wait string) {
	d.Files = append(d.Files, pr.Files...)
	d.SHAs = append(d.SHAs, pr.HeadSHA)
	type prKey struct {
		repo   string
		number int
	}
	seen := map[prKey]bool{{strings.ToLower(in.Repo), in.PR}: true}
	// covered[repo] holds the head shas a live PR of the task has in that repo;
	// this PR is open and being judged, so its head counts.
	covered := map[string][]string{strings.ToLower(in.Repo): {pr.HeadSHA}}
	var others []prKey
	add := func(repo string, number int) {
		k := prKey{strings.ToLower(repo), number}
		if number > 0 && !seen[k] {
			seen[k] = true
			others = append(others, k)
		}
	}
	for _, rp := range f.RunPRs {
		add(rp.Repo, rp.Number)
	}
	for i := range rec.PRs {
		add(rec.PRs[i].Repo, rec.PRs[i].Number)
	}
	for _, k := range others {
		other, why := a.otherPR(ctx, in.TenantID, t.ProjectID, k.repo, k.number)
		switch {
		case why != "":
			return tasktier.Diff{Unavailable: why}, ""
		case other == nil:
			continue // abandoned: not covered, adds nothing
		}
		covered[k.repo] = append(covered[k.repo], other.HeadSHA)
		d.Files = append(d.Files, other.Files...)
		d.SHAs = append(d.SHAs, other.HeadSHA)
	}
	for i := range rec.Branches {
		b := &rec.Branches[i]
		// A live PR covers the branch only at the branch's current head: an old
		// merged PR says nothing about commits pushed after it. An unknown head
		// (no sha recorded) is covered by any live PR of the repo.
		heads, has := covered[strings.ToLower(b.Repo)]
		if b.Name == taskkey.Branch(t.Key) && (!has || (b.LastSHA != "" && !slices.Contains(heads, b.LastSHA))) {
			return tasktier.Diff{}, fmt.Sprintf("%s: the task's branch in %s has no open or merged PR yet, and the PRs of a task are judged together; this PR is checked again when that one appears or is settled", tasktier.WaitPrefix, b.Repo)
		}
	}
	return d, ""
}

// otherPR reads another PR of the task. It returns nil for one closed without
// a merge, and why when it could not be read in full.
func (a *Activity) otherPR(ctx context.Context, tenantID string, projectID bson.ObjectID, repoName string, number int) (st *PRState, why string) {
	r, err := a.GitHub.Open(ctx, tenantID, projectID, repoName)
	if err != nil {
		return nil, fmt.Sprintf("repo %s of the task could not be opened", repoName)
	}
	s, err := r.PullRequest(ctx, number)
	if err != nil {
		return nil, fmt.Sprintf("PR #%d in %s could not be read", number, repoName)
	}
	if !s.Open && !s.Merged {
		return nil, ""
	}
	if listingFailed(&s) {
		return nil, fmt.Sprintf("the changed files of PR #%d in %s could not all be listed", number, repoName)
	}
	return &s, ""
}
