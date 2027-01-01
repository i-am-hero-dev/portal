package model

import (
	"cmp"
	"slices"
)

// changesNothing: the verdict says nothing about where the task stands. last are the
// newest ones before it that do, all of one millisecond, empty without one.
func (r *Review) changesNothing(last []*Comment) bool {
	if r.Verdict == ReviewOK && !r.Accepts() {
		return true // nobody knows who gave it
	}
	if r.Late {
		return true // its review was over
	}
	// It takes back an ok on another commit than the last ones.
	return r.TakesBack != "" && len(last) > 0 && !slices.ContainsFunc(last, func(c *Comment) bool {
		return !c.Review.Accepts() || c.Review.SHA == "" || r.MayBeAbout(c.Review.SHA)
	})
}

// newestVerdicts are the counting verdicts of the newest millisecond so far. They are
// added in the order of inOrder.
type newestVerdicts struct {
	all    []*Comment
	before []*Comment // what stood before the first back among them: the oks among them, else the newest ones before
}

// add reports whether c counts, and takes it in then. Backs of one millisecond are all
// compared with what stood before them, so none decides whether another one counts.
func (n *newestVerdicts) add(c *Comment) bool {
	same := len(n.all) > 0 && !c.CreatedAt.IsZero() && c.CreatedAt.Equal(n.all[0].CreatedAt)
	stood := n.all
	if same {
		stood = n.before
	}
	if c.Review.changesNothing(stood) {
		return false
	}
	switch {
	case !same && c.Review.Accepts():
		n.all, n.before = []*Comment{c}, []*Comment{c}
	case !same:
		n.all, n.before = []*Comment{c}, n.all
	case c.Review.Accepts():
		n.all, n.before = append(n.all, c), append(n.before, c)
	default:
		n.all = append(n.all, c)
	}
	return true
}

// CountingVerdicts are the verdicts that LastVerdict goes by, in their order; its last
// is the last of them. comments are oldest first.
func CountingVerdicts(comments []*Comment) []*Comment {
	var out []*Comment
	var newest newestVerdicts
	for _, c := range inOrder(comments) {
		if c.Review != nil && newest.add(c) {
			out = append(out, c)
		}
	}
	return out
}

// HandOverOf is the report that handed over what this verdict is about: the newest one
// before it that was ready for review and names the commit of the verdict, or the one it
// takes back. A verdict that says no commit is about the newest hand-over, not about the
// commit that LastVerdict fills in: that one may be from a report of progress. nil: nobody
// knows which one it was. comments are oldest first and hold the verdict.
func HandOverOf(comments []*Comment, verdict *Comment) *Comment {
	comments = inOrder(comments)
	sha := cmp.Or(verdict.Review.SHA, verdict.Review.TakesBack)
	for _, c := range slices.Backward(comments[:max(0, slices.Index(comments, verdict))]) {
		if c.Report == nil || c.Report.State != ReportReadyForReview {
			continue
		}
		if sha == "" || slices.ContainsFunc(c.Report.Commits, func(r CommitRef) bool { return hasCommit([]string{r.SHA}, sha) }) {
			return c
		}
	}
	return nil
}

// NewestHandOver is the report of the newest hand-over, nil without one.
func NewestHandOver(comments []*Comment) *Report {
	if c := NewestHandOverComment(comments); c != nil {
		return c.Report
	}
	return nil
}

// NewestHandOverComment is the comment of the newest hand-over, nil without one.
func NewestHandOverComment(comments []*Comment) *Comment {
	for _, c := range slices.Backward(inOrder(comments)) {
		if c.Report != nil && c.Report.State == ReportReadyForReview && c.MergedFrom == "" {
			return c
		}
	}
	return nil
}
