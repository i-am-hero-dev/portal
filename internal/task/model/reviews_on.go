package model

import (
	"cmp"
	"slices"
	"strings"

	"iamhero.dev/pkg/gitsha"
)

// ReviewsOn are the verdicts about the commit sha, also one that takes an ok back, or whose
// commit is only on the task t yet. Digits that two commits share name neither.
func ReviewsOn(comments []*Comment, t *Task, sha string) []*Comment {
	last, sha := t.VerdictCommit, strings.ToLower(sha)
	named := func(c *Comment) string {
		at := cmp.Or(c.Review.SHA, c.Review.TakesBack)
		if at == "" && last != nil && last.CommentID == c.ID {
			at = last.SHA
		}
		return strings.ToLower(at)
	}
	known := ReportedCommits(comments)
	for _, c := range comments {
		if c.Review != nil {
			known = append(known, named(c), c.Review.About)
		}
	}
	// A head may be named in full only by the review that was started for it.
	for i := range t.StartedReviews {
		known = append(known, t.StartedReviews[i].SHA)
	}
	names := func(at string) bool {
		short, long := at, sha
		if len(short) > len(long) {
			short, long = long, short
		}
		if len(short) < 7 || !strings.HasPrefix(long, short) {
			return false
		}
		return gitsha.Full(short) || !slices.ContainsFunc(known, func(k string) bool {
			k = strings.ToLower(k)
			return gitsha.Full(k) && strings.HasPrefix(k, short) && !strings.HasPrefix(k, long)
		})
	}
	var out []*Comment
	for _, c := range comments {
		if c.Review != nil && (names(named(c)) || names(strings.ToLower(c.Review.About))) {
			out = append(out, c)
		}
	}
	return out
}
