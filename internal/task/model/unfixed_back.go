package model

import "slices"

// OwnComments are those a merge did not bring from another task: its reviews are about that one.
func OwnComments(comments []*Comment) []*Comment {
	return slices.DeleteFunc(slices.Clone(comments), func(c *Comment) bool { return c.MergedFrom != "" })
}

// ImportedVerdict: a merge brought the review from another task, whose work it is about.
func (c *Comment) ImportedVerdict() bool { return c.Review != nil && c.MergedFrom != "" }

// UnfixedBack is the back that still stands and the commit it is about, nil without one:
// the newest counting verdict is a back, and no commit was pushed or reported since. named
// are those of a report that is not stored yet, heads the ends of the open pull requests.
// While there is an open one, only a commit that is one of those ends answers: a report is
// no push.
// A back that waits for a measurement is answered without a commit. comments are oldest first.
// next is the report that is not stored yet, nil without one.
func UnfixedBack(comments []*Comment, heads []string, next *Report) (back *Comment, sha string) {
	comments = OwnComments(comments)
	last, sha, _ := LastVerdict(comments)
	if last == nil || last.Review.Verdict != ReviewBack || last.Review.WaitsFor != nil || sha == "" {
		return nil, ""
	}
	open := len(heads) > 0
	proves := func(r CommitRef) bool { return !open || hasCommit(heads, r.SHA) }
	if open && !hasCommit(heads, sha) {
		return nil, ""
	}
	known, after := []string{sha}, false
	var inForce *Report // the newest hand-over after the back
	for _, c := range inOrder(comments) {
		after = after || c == last
		if c.Report == nil {
			continue
		}
		if after && c.Report.State == ReportReadyForReview {
			inForce = c.Report
		}
		for _, r := range c.Report.Commits {
			if after && proves(r) && !hasCommit(known, r.SHA) {
				return nil, ""
			}
			known = append(known, r.SHA)
		}
	}
	var named []CommitRef
	if next != nil {
		named, inForce = next.Commits, next
	}
	// Nothing to commit and no pull request left with the commit: the back is answered. Only
	// the hand-over in force says so, not a note of the work or an earlier hand-over.
	if !open && inForce != nil && inForce.NoCode ||
		slices.ContainsFunc(named, func(r CommitRef) bool { return proves(r) && !hasCommit(known, r.SHA) }) {
		return nil, ""
	}
	return last, sha
}
