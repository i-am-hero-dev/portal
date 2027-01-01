package model

import (
	"cmp"
	"slices"
	"time"
)

// EndedReview is a review of a commit that ended without an ok.
type EndedReview struct {
	SHA            string
	Started, Ended time.Time
	// NoVerdict: nobody gave one, so it said nothing about the commit.
	NoVerdict bool
	// CodexOnly: only a Codex session can answer it.
	CodexOnly bool
	// Beside reports whether the commit is work of its own next to SHA, such as one in
	// another repo: a verdict on it says nothing about SHA.
	Beside func(sha string) bool
	// Needs is set when the verdicts of other tasks are read: what accepting SHA takes.
	Needs []Need
}

// OKAnswers finds the ok that takes the place of the review, nil for none: one that is
// about the same commit, or about one that was first named after the review had started
// and that is not Beside it. An ok from before the review ended answers it only on the
// same commit, and only when that review gave no verdict. None counts while the last
// commits of the task are not accepted, or when work newer than its commit was sent back,
// before it or since. An ok on another
// commit that was there already says nothing about this one, and hides none that does.
// comments are oldest first.
func OKAnswers(comments []*Comment, r *EndedReview) *Comment {
	if !OKStands(comments) {
		return nil
	}
	comments = inOrder(comments)
	if r.Needs != nil {
		return answersNeeds(comments, r)
	}
	for i, c := range slices.Backward(comments) {
		if !c.okCounts(r.CodexOnly) {
			continue
		}
		v := c.Review
		after := c.CreatedAt.After(r.Ended)
		later := comments[i+1:]
		if hasCommit([]string{r.SHA}, v.SHA) {
			if (after || r.NoVerdict) && !sentBack(later, func(sha string) bool { return sha == "" || hasCommit([]string{r.SHA}, sha) }) {
				return c
			}
			continue
		}
		if !after || r.Beside(v.SHA) || namedBefore(comments, v.SHA, r.Started) {
			continue
		}
		since := sentBack(later, func(sha string) bool { return sha == "" || !r.Beside(sha) })
		newer := sentBack(comments[:i], func(sha string) bool {
			return namedLater(comments, sha, v.SHA) && !r.Beside(sha)
		})
		if !since && !newer {
			return c
		}
	}
	return nil
}

// answersNeeds is OKAnswers with the verdicts of other tasks: every need takes an ok, and
// no later commit stands for it, which is decided on the task's own alone.
func answersNeeds(comments []*Comment, r *EndedReview) (found *Comment) {
	for _, n := range r.Needs {
		i := len(comments) - 1
		for i >= 0 && (!comments[i].okCounts(r.CodexOnly) || !hasCommit(n.Ends, comments[i].Review.SHA)) {
			i--
		}
		if i < 0 || !comments[i].CreatedAt.After(r.Ended) && !r.NoVerdict ||
			sentBack(comments[i+1:], func(sha string) bool { return sha == "" || hasCommit(n.Work, sha) }) {
			return nil
		}
		found = comments[i]
	}
	return found
}

// sentBack: one of the comments is a back about a commit that matters, "" when it names none.
func sentBack(comments []*Comment, matters func(sha string) bool) bool {
	return slices.ContainsFunc(comments, func(c *Comment) bool {
		if c.Review == nil || c.Review.Late || c.Review.ofReport() || c.Review.Verdict == ReviewOK {
			return false
		}
		return matters(cmp.Or(c.Review.SHA, c.Review.TakesBack))
	})
}

// namedLater: a report or a review named the commit sha first after the other one. When both
// were first named in one millisecond, its comments have no order: sha is later when one
// order of them makes it so, that is when a comment names the other one without sha, or
// before it in its list.
func namedLater(comments []*Comment, sha, other string) bool {
	at, otherAt := firstNaming(comments, sha), firstNaming(comments, other)
	if at < 0 || otherAt < 0 {
		return at > otherAt
	}
	first := min(at, otherAt)
	moment := comments[first : first+sameMoment(comments[first:])]
	if max(at, otherAt) >= first+len(moment) {
		return at > otherAt
	}
	return slices.ContainsFunc(moment, func(c *Comment) bool {
		place, otherPlace := placeIn(c, sha), placeIn(c, other)
		return otherPlace >= 0 && (place < 0 || place > otherPlace)
	})
}

// firstNaming is the first comment that names the commit, -1 for none.
func firstNaming(comments []*Comment, sha string) int {
	return slices.IndexFunc(comments, func(c *Comment) bool { return placeIn(c, sha) >= 0 })
}

// placeIn is the place of the commit among those that a comment names, -1 for none.
func placeIn(c *Comment, sha string) int {
	named := reportedIn(c)
	if c.Review != nil {
		named = []string{cmp.Or(c.Review.SHA, c.Review.TakesBack)}
	}
	return slices.IndexFunc(named, func(s string) bool { return hasCommit([]string{s}, sha) })
}

// namedBefore: a report or a review named the commit before at.
func namedBefore(comments []*Comment, sha string, at time.Time) bool {
	return slices.ContainsFunc(comments, func(c *Comment) bool {
		if !c.CreatedAt.Before(at) {
			return false
		}
		return c.Review != nil && hasCommit([]string{sha}, c.Review.SHA) ||
			c.Report != nil && slices.ContainsFunc(c.Report.Commits, func(ref CommitRef) bool { return hasCommit([]string{sha}, ref.SHA) })
	})
}
