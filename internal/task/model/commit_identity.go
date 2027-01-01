package model

import (
	"cmp"
	"slices"
	"strings"
)

// fullSHA is the length of a commit id that is not cut.
const fullSHA = 40

// AmbiguousCommit is the first of named that fits more than one of the commits known while a
// back on a commit is the newest verdict, "" when none does. Which of them is meant decides
// whether the back is answered. A prefix that fits none is a commit of its own.
func AmbiguousCommit(comments []*Comment, heads PullHeads, named []CommitRef) string {
	comments = OwnComments(comments)
	last, _, _ := LastVerdict(comments)
	if last == nil || last.Review.Verdict != ReviewBack || last.Review.WaitsFor != nil ||
		cmp.Or(last.Review.SHA, last.Review.TakesBack) == "" {
		return ""
	}
	known := slices.Clone(heads.Last)
	for old := range heads.Replaced {
		known = append(known, old)
	}
	for _, c := range comments {
		if c.Review != nil {
			known = append(known, c.Review.SHA, c.Review.TakesBack)
		}
		if c.Report != nil {
			for _, r := range c.Report.Commits {
				known = append(known, r.SHA)
			}
		}
	}
	for _, r := range named {
		fits := map[string]bool{}
		for _, sha := range known {
			if len(sha) == fullSHA && strings.HasPrefix(strings.ToLower(sha), r.SHA) {
				fits[strings.ToLower(sha)] = true
			}
		}
		if len(fits) > 1 {
			return r.SHA
		}
	}
	return ""
}
