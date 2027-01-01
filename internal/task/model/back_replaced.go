package model

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"iamhero.dev/pkg/gitsha"
)

// PullHeads are the ends of the open pull requests of a task.
type PullHeads struct {
	// Last are their last commits.
	Last []string
	// Replaced has for each earlier last commit those that are there now, one for each
	// open pull request that had it; without one, of the pull requests that are merged.
	Replaced map[string][]string
}

// MergedPast: no pull request is open, and one that had sha was merged at a later commit.
func (h PullHeads) MergedPast(sha string) bool {
	if len(h.Last) > 0 {
		return false
	}
	for old := range h.Replaced {
		if hasCommit([]string{old}, sha) {
			return true
		}
	}
	return false
}

// BackReplaced: a back moved the task to in progress, nobody moved it since, and its
// commit then got an ok that counts, with no newer commit handed over. Nothing the
// back asked for is left, so its move is without a reason. all are oldest first; what a
// merge brought from another task decides nothing.
func (t *Task) BackReplaced(all []*Comment, heads PullHeads) bool {
	status, move := t.WorkMove()
	if move == nil || status != StatusInProgress {
		return false
	}
	comments := slices.DeleteFunc(slices.Clone(all), func(c *Comment) bool { return c.MergedFrom != "" })
	if move.To != StatusInProgress || move.SentBackAt == "" || !okSince(comments, move.SentBackAt, move.ChangedAt) {
		return false
	}
	before, after := aroundBack(comments, move)
	return !backLeft(comments, after, heads) && StandingBack(comments, move.SentBackAt) == nil && !heads.sentBack(comments) && stillLast(comments, heads.Last, move.SentBackAt) &&
		(len(heads.Last) == 0 || !newWork(comments, before, after, heads, move.SentBackAt))
}

// sentBack: a back stands on a head of an open pull request, or on one that a push put
// in the place of an earlier one.
func (h PullHeads) sentBack(comments []*Comment) bool {
	now := slices.Clone(h.Last)
	for _, replaced := range h.Replaced {
		now = append(now, replaced...)
	}
	return slices.ContainsFunc(now, func(sha string) bool { return StandingBack(comments, sha) != nil })
}

// aroundBack splits the comments at the back that made the move: what was there already,
// and what is new. Nobody knows the order of two in one millisecond, so one of the
// millisecond of the back is taken for new: then the task stays with its author.
func aroundBack(comments []*Comment, move *StatusChange) (before, after []*Comment) {
	var back *Comment
	at := move.ChangedAt
	for _, c := range comments {
		if r := c.Review; !c.CreatedAt.After(move.ChangedAt) && r != nil && r.Verdict == ReviewBack && !r.Late && hasCommit([]string{move.SentBackAt}, r.SHA) {
			back, at = c, c.CreatedAt
		}
	}
	for _, c := range comments {
		switch {
		case c == back:
		case c.CreatedAt.Before(at):
			before = append(before, c)
		default:
			after = append(after, c)
		}
	}
	return before, after
}

// backLeft: one of the backs in after has no ok on its own commit after it. Nothing
// answers one that names no commit but another hand-over. One that takes back an ok on
// another commit asks for nothing here, nor does one on a commit that a push replaced
// with an accepted one.
func backLeft(comments, after []*Comment, heads PullHeads) bool {
	return slices.ContainsFunc(after, func(c *Comment) bool {
		r := c.Review
		if r == nil || r.ofReport() || r.Verdict != ReviewBack || r.Late || r.TakesBack != "" {
			return false
		}
		return r.SHA == "" || !okSince(comments, r.SHA, c.CreatedAt) && !heads.replacedByAccepted(comments, r.SHA)
	})
}

// replacedByAccepted: sha was the last commit of a pull request, and one that took its
// place is accepted. Those of other open pull requests are looked at by themselves.
func (h PullHeads) replacedByAccepted(comments []*Comment, sha string) bool {
	for old, now := range h.Replaced {
		if hasCommit([]string{old}, sha) && slices.ContainsFunc(now, func(s string) bool { return accepted(comments, s) }) {
			return true
		}
	}
	return false
}

// accepted: an ok that counts names the commit, and no back on it came with it or later.
func accepted(comments []*Comment, sha string) bool {
	return slices.ContainsFunc(comments, func(ok *Comment) bool {
		if r := ok.Review; r == nil || r.Verdict != ReviewOK || !r.countsAtCommit() || !namesInFull(r.SHA, sha) {
			return false
		}
		return !slices.ContainsFunc(comments, func(c *Comment) bool {
			r := c.Review
			return r != nil && r.Verdict == ReviewBack && r.countsAtCommit() && hasCommit([]string{sha}, cmp.Or(r.SHA, r.TakesBack)) && !c.CreatedAt.Before(ok.CreatedAt)
		})
	})
}

// namesInFull: at is the full id of the commit sha, of which a back or a report may have
// only the first digits. An ok with fewer digits may be about another commit that begins
// the same, also when the back has as few.
func namesInFull(at, sha string) bool {
	at = strings.ToLower(at)
	return sha != "" && gitsha.Full(at) && strings.HasPrefix(at, strings.ToLower(sha))
}

// okSince: an ok that counts and names the commit in full came after at, and its reviewer
// did not take it back.
func okSince(comments []*Comment, sha string, at time.Time) bool {
	return slices.ContainsFunc(comments, func(c *Comment) bool {
		return c.Review != nil && c.Review.Verdict == ReviewOK && c.Review.countsAtCommit() && !c.Review.Late && c.CreatedAt.After(at) && namesInFull(c.Review.SHA, sha) && !takenBack(comments, c)
	})
}

// takenBack: a back that takes back an ok on this commit came with the ok or later.
func takenBack(comments []*Comment, ok *Comment) bool {
	return slices.ContainsFunc(comments, func(c *Comment) bool {
		return c.Review != nil && c.Review.TakesBack != "" && hasCommit([]string{ok.Review.SHA}, c.Review.TakesBack) && !c.CreatedAt.Before(ok.CreatedAt)
	})
}

// stillLast: the ok on sha is about the last work. In a pull request that is what was
// pushed, whatever the reports name: sha is its last commit. Another pull request of
// the task may wait for its review, as before the back, but no back on it may stand.
func stillLast(comments []*Comment, heads []string, sha string) bool {
	if len(heads) == 0 {
		return OKStands(comments) && reportedLast(comments, sha)
	}
	return slices.ContainsFunc(heads, func(h string) bool { return strings.EqualFold(h, sha) }) && okNames(comments, sha) &&
		!slices.ContainsFunc(heads, func(h string) bool { return backStands(comments, h) })
}

// newWork: a report after the back brought another commit than sha, or an open pull request
// ends in one that nobody named before the back; and neither that commit nor the one that
// a push put in its place is accepted.
func newWork(comments, before, after []*Comment, heads PullHeads, sha string) bool {
	known, brought := []string{sha}, slices.Clone(heads.Last)
	for _, c := range before {
		if c.Review != nil {
			known = append(known, c.Review.SHA)
		}
		known = append(known, reportedIn(c)...)
	}
	for _, c := range after {
		brought = append(brought, reportedIn(c)...)
	}
	return slices.ContainsFunc(brought, func(s string) bool {
		return !hasCommit(known, s) && !accepted(comments, s) && !heads.replacedByAccepted(comments, s)
	})
}

func reportedIn(c *Comment) []string {
	if c.Report == nil {
		return nil
	}
	out := make([]string, len(c.Report.Commits))
	for i := range c.Report.Commits {
		out[i] = c.Report.Commits[i].SHA
	}
	return out
}

// reportedLast: sha is among the commits that the last report with new ones brought,
// or no report names any. When the reports name others only, nothing says which of
// them is newer than sha, so it is not taken for the last. Nor is it once a report
// after the first back on sha, or in its millisecond, brought another commit, also one
// that names both. Reports of one millisecond have no order: when one of them brought
// another commit, that may be the last.
func reportedLast(comments []*Comment, sha string) bool {
	var known, group, last []string // group: what the reports of this millisecond brought
	var at time.Time
	tied := false // more than one report of a millisecond brought last
	first := slices.IndexFunc(comments, func(c *Comment) bool {
		return c.Review != nil && c.Review.Verdict == ReviewBack && !c.Review.Late && hasCommit([]string{sha}, c.Review.SHA)
	})
	isOther := func(s string) bool { return !hasCommit([]string{sha}, s) }
	for _, c := range comments {
		if !c.CreatedAt.Equal(at) {
			known, group, at = append(known, group...), nil, c.CreatedAt
		}
		var fresh []string
		for _, s := range reportedIn(c) {
			if !hasCommit(known, s) {
				fresh = append(fresh, s)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		if first >= 0 && !c.CreatedAt.Before(comments[first].CreatedAt) && slices.ContainsFunc(fresh, isOther) {
			return false
		}
		tied = len(group) > 0
		group = append(group, fresh...)
		last = group
	}
	return len(last) == 0 || hasCommit(last, sha) && (!tied || !slices.ContainsFunc(last, isOther))
}

// backStands: a back that counts and may be about the commit has no ok on it after it.
func backStands(comments []*Comment, head string) bool {
	return slices.ContainsFunc(comments, func(c *Comment) bool {
		r := c.Review
		return r != nil && r.Verdict == ReviewBack && !r.Late && r.MayBeAbout(head) && !okSince(comments, head, c.CreatedAt)
	})
}
