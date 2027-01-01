package model

import (
	"slices"
	"strings"
)

// convergeWithin is how many backs in a row are normal. From the next one on,
// only new points in each mean that the rounds do not converge.
const convergeWithin = 2

// LastCodexBack is the review a new Codex review follows up on: the newest
// verdict of a Codex session, when it is a back that names its commit and nobody
// accepted another commit after it. comments are in the order of time.
func LastCodexBack(comments []*Comment) *Review {
	var accepted []string
	for _, c := range slices.Backward(comments) {
		if c.Review == nil || c.Review.Late || c.MergedFrom != "" {
			continue
		}
		r := c.Review
		switch {
		case ByCodex(c.AuthorID, c.AuthorName):
			// Another reviewer may accept the commit that this one sends back.
			other := slices.ContainsFunc(accepted, func(sha string) bool { return sha != r.SHA })
			if r.Verdict == ReviewBack && r.SHA != "" && !other {
				return r
			}
			return nil
		case r.Accepts():
			accepted = append(accepted, r.SHA)
		}
	}
	return nil
}

// LastBack is the comment with the newest back that still stands, whoever gave it and
// on whichever commit: nobody accepted another commit after it, and no reviewer of its
// kind (Codex or not) the same one. comments are in the order of time.
func LastBack(comments []*Comment) *Comment {
	var accepted []*Comment
	for _, c := range slices.Backward(comments) {
		r := c.Review
		if r == nil || r.Late || c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		if r.Accepts() {
			accepted = append(accepted, c)
		}
		if r.Verdict != ReviewBack {
			continue
		}
		if slices.ContainsFunc(accepted, func(ok *Comment) bool { return !sameCommit(ok.Review.SHA, r.SHA) }) {
			return nil
		}
		codex := ByCodex(c.AuthorID, c.AuthorName)
		if !slices.ContainsFunc(accepted, func(ok *Comment) bool { return ByCodex(ok.AuthorID, ok.AuthorName) == codex }) {
			return c
		}
	}
	return nil
}

// AfterBack reports whether a review of the commit sha ("" when not known) follows
// up on a back, so that a new finding may become a follow-up. Verdicts on that same
// commit are of the same round: nothing was fixed since.
func AfterBack(comments []*Comment, sha string) bool {
	same := func(r *Review) bool { return sameCommit(r.SHA, sha) }
	if r := LastCodexBack(comments); r != nil && !same(r) { // what a hosted reviewer is told
		return true
	}
	for _, c := range slices.Backward(comments) {
		if c.Review == nil || c.Review.Late || c.MergedFrom != "" || c.Review.Verdict == ReviewOK && !c.Review.Accepts() || same(c.Review) {
			continue
		}
		return c.Review.Verdict == ReviewBack
	}
	return false
}

// sameCommit: both are known, and one may be the short form of the other.
func sameCommit(a, b string) bool {
	return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

// NewPointRounds returns how many points each of the last rounds of review named,
// the oldest first, when they are backs in a row, all but the first with only new
// points, and there are more than convergeWithin. Otherwise nil: a point that is
// still open is no new finding. Verdicts on one commit are one round, since nothing
// was fixed between them: a back stands next to an ok, in whichever order they came.
// reviews are the verdicts of one task in the order of time.
func NewPointRounds(reviews []*Review) []int {
	var rounds []round
	for _, c := range byCommit(reviews) {
		if !c.back || len(rounds) > 0 && repeats(c.points, rounds[len(rounds)-1].points) {
			rounds = nil
		}
		if c.back {
			rounds = append(rounds, c)
		}
	}
	if len(rounds) <= convergeWithin {
		return nil
	}
	out := make([]int, len(rounds))
	for i := range rounds {
		out[i] = len(rounds[i].points)
	}
	return out
}

// round is what the reviews of one commit say together.
type round struct {
	sha    string
	back   bool // at least one of them sent it back
	points []ReviewPoint
}

// byCommit joins the verdicts that count into one round per commit, in the order of
// the first verdict on each. A verdict without a commit is a round of its own.
func byCommit(reviews []*Review) []round {
	var out []round
	for _, r := range reviews {
		if r.Late || r.Verdict == ReviewOK && !r.Accepts() { // it decided nothing
			continue
		}
		i := slices.IndexFunc(out, func(c round) bool { return sameCommit(c.sha, r.SHA) })
		if i < 0 {
			i, out = len(out), append(out, round{sha: r.SHA})
		}
		if r.Verdict == ReviewBack {
			out[i].back, out[i].points = true, slices.Concat(out[i].points, r.Points)
		}
	}
	return out
}

// repeats: one of the points was in the round before, as its reviewer says or
// word for word.
func repeats(points, before []ReviewPoint) bool {
	plain := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	return slices.ContainsFunc(points, func(p ReviewPoint) bool {
		return p.Unfixed || slices.ContainsFunc(before, func(b ReviewPoint) bool { return plain(b.What) == plain(p.What) })
	})
}
