package model

import (
	"slices"
	"time"
)

// FixHandedOver reports whether, after the back on sha, an ok of that commit or a hand-over
// of a fix was stored, no later than until. heads are the ends of the open pull requests: with
// one, the report has to name such an end, so that a push that nobody handed over is no fix.
// comments are oldest first.
func FixHandedOver(comments []*Comment, sha string, heads []string, until time.Time) bool {
	own := inOrder(OwnComments(comments))
	last := -1
	for i, c := range own {
		if c.Review != nil && c.Review.Verdict == ReviewBack && c.Review.MayBeAbout(sha) {
			last = i
		}
	}
	if last < 0 {
		return false
	}
	fix := func(r CommitRef) bool {
		return !hasCommit([]string{sha}, r.SHA) && (len(heads) == 0 || hasCommit(heads, r.SHA))
	}
	return slices.ContainsFunc(own[last+1:], func(c *Comment) bool {
		if c.CreatedAt.After(until) {
			return false
		}
		if c.Review != nil {
			return c.Review.Verdict == ReviewOK && c.Review.MayBeAbout(sha)
		}
		r := c.Report
		return r != nil && r.State == ReportReadyForReview && (r.NoCode && len(heads) == 0 || slices.ContainsFunc(r.Commits, fix))
	})
}
