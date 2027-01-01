package release

import (
	"slices"
	"strings"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	releasemodel "iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// AsksLine reports whether the stored line can say that a reported commit is on main.
func (f *CloseFacts) AsksLine() bool { return f.Delivery != nil && len(f.reportedElsewhere()) > 0 }

// covered: a commit that needs no ok of its own, beside a merged pull request of the
// task whose head has one. It is under that head, and under no merged one without an ok,
// or it was on main when that ok came.
func (f *CloseFacts) covered(sha string) bool {
	if f.Delivery == nil {
		return false
	}
	found := false
	same := func(c string) bool { return sameCommit(c, sha) }
	for i := range f.Delivery.PRs {
		pr := &f.Delivery.PRs[i]
		// With Work it is the pull request of another task, whose ok may be of less.
		if pr.State != deliverymodel.PRMerged || pr.Work != "" {
			continue
		}
		merged := lastCommit{sha: pr.MergeSHA, head: pr.HeadSHA, repo: pr.Repo}
		under := slices.ContainsFunc(pr.Commits, same)
		if f.accepted(merged) == nil {
			if under {
				return false
			}
			continue
		}
		// Main grows after a review: an ok from before the hand-over says nothing of what it lists.
		found = found || under || f.acceptedSince(merged, f.HandOver.CreatedAt) && onMain(f.Line, pr, sha)
	}
	return found
}

// reviewedUnderSince: an ok at since or later, such as one of another task, accepts the merged
// pull request that has a commit of the hand-over.
func (f *CloseFacts) reviewedUnderSince(since time.Time) bool {
	if f.Delivery == nil || !f.handOverNamesCommits() {
		return false
	}
	return slices.ContainsFunc(f.Delivery.PRs, func(pr deliverymodel.PR) bool {
		merged := lastCommit{sha: pr.MergeSHA, head: pr.HeadSHA, repo: pr.Repo}
		return pr.State == deliverymodel.PRMerged && f.acceptedSince(merged, since) &&
			slices.ContainsFunc(f.HandOver.Report.Commits, func(r taskmodel.CommitRef) bool {
				return slices.ContainsFunc(pr.Commits, func(c string) bool { return sameCommit(c, r.SHA) })
			})
	})
}

// onMain reports whether the stored line has the commit on the branch that pr went into.
// Line.Heads does not say it: a forced push may have taken one of them off.
func onMain(l *releasemodel.Line, pr *deliverymodel.PR, sha string) bool {
	if l == nil || pr.Base != "" || !strings.EqualFold(pr.Repo, l.Repo) {
		return false
	}
	same := func(c string) bool { return sameCommit(c, sha) }
	return l.Find(sha) >= 0 || slices.ContainsFunc(l.Shipped, same)
}

// shortSHAs names commits in a refusal.
func shortSHAs(commits []lastCommit) string {
	out := make([]string, 0, len(commits))
	for _, c := range commits {
		out = append(out, c.sha[:min(8, len(c.sha))])
	}
	return strings.Join(out, ", ")
}
