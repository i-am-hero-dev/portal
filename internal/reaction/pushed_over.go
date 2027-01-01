package reaction

import (
	"context"
	"fmt"
	"slices"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/taskkey"
)

// pushedOver returns the repo of a reported commit that a forced push took out of the
// task's work, "" for any other. The proof is that the task's own branch had it before,
// and that nothing current contains it. A commit that was only seen somewhere, or that
// nobody told of, is not such a one: it is looked for as ever.
func (p *Planner) pushedOver(ctx context.Context, tenantID, sha string, rec *deliverymodel.Delivery, repos []string) (string, error) {
	sha = strings.ToLower(sha)
	if !gitsha.Full(sha) {
		return "", nil
	}
	for _, repo := range repos {
		old := oldHeads(rec, repo)
		if len(old) == 0 || len(rec.OwnPRsIn(repo)) == 0 {
			continue // nothing says what took its place
		}
		tips := currentTips(rec, repo)
		if slices.Contains(tips, sha) {
			return "", nil
		}
		if in, err := p.partOf(ctx, tenantID, repo, sha, append(tips, "")); err != nil || in { // "" is the default branch
			return "", err
		}
		had := slices.Contains(old, sha)
		if !had {
			var err error
			if had, err = p.partOf(ctx, tenantID, repo, sha, old); err != nil {
				return "", err
			}
		}
		if had {
			return repo, nil
		}
	}
	return "", nil
}

// partOf: one of heads is the commit or was made on it.
func (p *Planner) partOf(ctx context.Context, tenantID, repo, sha string, heads []string) (bool, error) {
	for _, head := range heads {
		in, err := p.Commits.Contains(ctx, tenantID, repo, head, sha)
		if err != nil {
			return false, fmt.Errorf("look whether %s is still part of the work in %s: %w", sha, repo, err)
		}
		if in {
			return true, nil
		}
	}
	return false, nil
}

// oldHeads are the commits that the task's own branch ended with before, the newest first.
func oldHeads(rec *deliverymodel.Delivery, repo string) []string {
	var old []string
	for _, pr := range rec.OwnPRsIn(repo) {
		old = append(old, pr.OldHeads...)
	}
	for i := range rec.Branches {
		if b := &rec.Branches[i]; b.Name == taskkey.Branch(rec.TaskKey) && strings.EqualFold(b.Repo, repo) {
			old = append(old, b.Old...)
		}
	}
	slices.Reverse(old)
	return old
}

// currentTips are the last commits of what the task has in the repo now: its pull requests
// and its branches. GitHub may tell of a push to the task's own branch before it tells of
// the pull request, or after it: then that branch is one of the old heads and no tip.
func currentTips(rec *deliverymodel.Delivery, repo string) []string {
	var tips []string
	for i := range rec.PRs {
		if pr := &rec.PRs[i]; strings.EqualFold(pr.Repo, repo) && pr.HeadSHA != "" {
			tips = append(tips, pr.HeadSHA)
		}
	}
	for i := range rec.Branches {
		b := &rec.Branches[i]
		if !strings.EqualFold(b.Repo, repo) || b.LastSHA == "" || slices.Contains(tips, b.LastSHA) {
			continue
		}
		if !behind(rec, b) {
			tips = append(tips, b.LastSHA)
		}
	}
	return tips
}

// behind: b is the task's own branch, and its pull request had moved on from the commit
// that b still ends with. A merged one ends where it was merged, and what comes to the
// branch later is new work. So there b must never have been told of that end, and the
// pull request never have left it: in doubt the commit is still work.
func behind(rec *deliverymodel.Delivery, b *deliverymodel.Branch) bool {
	return b.Name == taskkey.Branch(rec.TaskKey) && slices.ContainsFunc(rec.PRs, func(pr deliverymodel.PR) bool { //nolint:gocritic // a few
		if pr.Fork || pr.Branch != b.Name || !strings.EqualFold(pr.Repo, b.Repo) || !slices.Contains(pr.OldHeads, b.LastSHA) {
			return false
		}
		return pr.State == deliverymodel.PROpen ||
			pr.State == deliverymodel.PRMerged && !slices.Contains(b.Old, pr.HeadSHA) && !slices.Contains(pr.OldHeads, pr.HeadSHA)
	})
}

// leftOut: a hand-over named the commit when it had been pushed over, its repo has a review
// that counts, and the commit did not come back since.
func leftOut(all []Record, rec *deliverymodel.Delivery, sha string) bool {
	return slices.ContainsFunc(all, func(r Record) bool {
		return slices.ContainsFunc(r.Left, func(l string) bool { return SameCommit(l, sha) }) &&
			slices.ContainsFunc(all, func(now Record) bool { return !now.Stale && now.Repo == r.Repo }) &&
			!cameBack(rec, r.Repo, strings.ToLower(sha))
	})
}

// cameBack: by what the record has, the commit is on the default branch, in a pull request
// or in a branch of the task. GitHub cannot be asked here.
func cameBack(rec *deliverymodel.Delivery, repo, sha string) bool {
	for _, tip := range currentTips(rec, repo) {
		if below, _ := rec.Trail(&deliverymodel.PR{Repo: repo, HeadSHA: tip}); tip == sha || slices.Contains(below, sha) {
			return true
		}
	}
	return slices.ContainsFunc(rec.PRs, func(p deliverymodel.PR) bool { return slices.Contains(p.Commits, sha) }) || //nolint:gocritic // a few
		slices.ContainsFunc(rec.Commits, func(c deliverymodel.Commit) bool { return c.OnDefault && c.SHA == sha }) //nolint:gocritic // at most MaxCommits
}
