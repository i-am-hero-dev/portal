package model

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"iamhero.dev/pkg/gitsha"
)

// StandsBeside makes the back r on the commit sha a record beside the ok that the
// commit has from another reviewer, and reports whether it did: one commit has one
// verdict that counts, and points that are no blocker do not take it away. They
// become follow-ups, all of them: Normalize allows a Late review as many as a review
// can have of both. A blocker, a point that was still open, and a review that was
// asked for once more with a reason count as they are. r has passed Normalize, so it
// is no back of nits alone. author is who gives r; comments are oldest first.
func (r *Review) StandsBeside(comments []*Comment, sha, author string) bool {
	if r.Verdict != ReviewBack || r.Again != "" || len(r.Points) == 0 ||
		slices.ContainsFunc(r.Points, func(p ReviewPoint) bool { return p.sendsBack() }) {
		return false
	}
	ok := OwnVerdict(comments, sha, false, false)
	if sha == "" || ok == nil || !ok.Review.Accepts() || ok.AuthorID == author || Ended(comments, ok, sha) {
		return false
	}
	r.Verdict, r.Late, r.BackStays = ReviewOK, true, true
	r.FollowUps, r.Points = append(r.FollowUps, r.Points...), nil
	r.WaitsFor = nil // it does not send the task back
	return true
}

// SetAside makes a verdict at a commit that is not the work of the task a record that
// decides nothing: it says nothing about the task, ok or back.
func (r *Review) SetAside() { r.Foreign, r.Late, r.SHA, r.WaitsFor = true, true, "", nil }

// SetOver is SetAside for a verdict whose review was ended or replaced before it came.
func (r *Review) SetOver() {
	r.SetAside()
	r.Over = true
}

// ReportedCommits are the commits that the reports of a task name as its work.
func ReportedCommits(comments []*Comment) []string {
	var out []string
	for _, c := range comments {
		if c.Report == nil {
			continue
		}
		for i := range c.Report.Commits {
			out = append(out, c.Report.Commits[i].SHA)
		}
	}
	return out
}

// OwnCodexVerdict is OwnVerdict for a commit that takes the ok of Codex only: an ok of
// Codex from after that time (zero: from any), or a back that nothing took away. Any later ok on the commit
// takes a back away, also one that is not enough itself. An ok of Codex before a back that
// names no commit does not count, as in OKAnswers: that back may be about any commit.
// comments are oldest first.
func OwnCodexVerdict(comments []*Comment, sha string, after time.Time) *Comment {
	accepted, passed := false, false // passed: a back without a commit came later
	for _, c := range slices.Backward(inOrder(comments)) {
		r := c.Review
		if r != nil && r.Verdict == ReviewBack && !r.Late && !r.ofReport() && cmp.Or(r.SHA, r.TakesBack) == "" {
			passed = true
		}
		if r == nil || !hasCommit([]string{cmp.Or(r.SHA, r.TakesBack)}, sha) {
			continue
		}
		codex := !r.ReviewerUnknown && strings.Contains(c.AuthorID, "#codex-")
		switch {
		case !codex && !r.countsAtCommit():
		case r.Verdict == ReviewOK && codex && !passed && (after.IsZero() || c.CreatedAt.After(after)):
			return c
		case r.Verdict == ReviewOK:
			accepted = true
		case accepted:
			return nil
		default:
			return c
		}
	}
	return nil
}

// NamedInFull leaves out the verdicts that have only the first digits of their commit: they
// may be about another one. A back that names none stays.
func NamedInFull(comments []*Comment) []*Comment {
	return slices.DeleteFunc(slices.Clone(comments), func(c *Comment) bool { return c.Review != nil && c.Review.byFirstDigits() })
}

func (r *Review) byFirstDigits() bool {
	at := cmp.Or(r.SHA, r.TakesBack)
	return at != "" && !gitsha.Full(strings.ToLower(at))
}

// Ended: a back came with the ok or after it that may be about one of shas, but does not say
// so: it names no commit, or only the first digits. It ends the ok, as in OKAnswers, and is
// itself no verdict of the commit, so the commit may be reviewed again.
func Ended(comments []*Comment, ok *Comment, shas ...string) bool {
	return slices.ContainsFunc(comments, func(c *Comment) bool {
		r := c.Review
		if r == nil || r.ofReport() || r.Verdict != ReviewBack || r.Late || c.CreatedAt.Before(ok.CreatedAt) {
			return false
		}
		return cmp.Or(r.SHA, r.TakesBack) == "" || r.byFirstDigits() && slices.ContainsFunc(shas, r.MayBeAbout)
	})
}

// StandingVerdict is OwnVerdict without the verdicts that may be about another commit, and
// without an ok that a back Ended.
func StandingVerdict(comments []*Comment, sha string, byCodex, codexNeeded bool) *Comment {
	own := OwnVerdict(NamedInFull(comments), sha, byCodex, codexNeeded)
	if own != nil && own.Review.Accepts() && Ended(comments, own, sha) {
		return nil
	}
	return own
}
