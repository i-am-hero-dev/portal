package model

import "strings"

// NotShownAsOthers finds the first of the commits that may be the work of a
// session that did not say which one it is, "" when there is none. A commit is
// shown to be another session's when a report handed it over, and neither the
// reviewer nor a session that named only its key reported it as well.
// comments are the task's, same as for Authors.
func NotShownAsOthers(comments []*Comment, shas []string, key, reviewer string, same func(a, b string) bool) string {
	for _, sha := range shas {
		shown := false
		for _, c := range comments {
			if c.Report == nil || !c.Report.names(sha) {
				continue
			}
			if by := handedOverBy(c); by == key || same(by, reviewer) {
				return sha
			}
			shown = shown || c.Report.State == ReportReadyForReview
		}
		if !shown {
			return sha
		}
	}
	return ""
}

// names reports whether the report lists the commit with this full sha, by 7 of
// its digits or more.
func (r *Report) names(sha string) bool {
	for i := range r.Commits {
		if short := strings.ToLower(r.Commits[i].SHA); len(short) >= 7 && strings.HasPrefix(sha, short) {
			return true
		}
	}
	return false
}
