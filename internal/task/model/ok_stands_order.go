package model

import (
	"cmp"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OKStands reports whether the newest verdict among a task's reviews and
// reports is ok and about the newest commits. Commits are newer when a report
// after the verdict names one nobody had named by then, or when the verdict
// says which commit it read and a later report brought others before the verdict
// was given. Comments of one millisecond have no order, so the task waits when an
// order of them would make it wait. comments are oldest first.
func OKStands(comments []*Comment) bool {
	var s standing
	if c := NewestHandOverComment(comments); c != nil {
		s.newest = c.ID
	}
	for len(comments) > 0 {
		n := sameMoment(comments)
		s.take(comments[:n])
		comments = comments[n:]
	}
	return s.ok
}

// sameMoment is how many of the first comments are of one millisecond. Comments
// without a time are taken as they were read.
func sameMoment(comments []*Comment) int {
	at := comments[0].CreatedAt
	if at.IsZero() {
		return 1
	}
	if n := slices.IndexFunc(comments, func(c *Comment) bool { return !c.CreatedAt.Equal(at) }); n > 0 {
		return n
	}
	return len(comments)
}

// inOrder is comments with those of one millisecond in the order reports, oks, backs. They
// are read in the order of their ids, which says nothing, so a back wins over an ok, and
// comments of one kind are sorted by what they say.
func inOrder(comments []*Comment) []*Comment {
	kind := func(c *Comment) int {
		switch {
		case c.Review == nil:
			return 0
		case c.Review.Verdict == ReviewOK:
			return 1
		}
		return 2
	}
	out := slices.Clone(comments)
	for rest := out; len(rest) > 0; {
		n := sameMoment(rest)
		slices.SortStableFunc(rest[:n], func(a, b *Comment) int {
			if a.Review == nil || b.Review == nil {
				return cmp.Or(kind(a)-kind(b), slices.Compare(reportedIn(a), reportedIn(b)))
			}
			return cmp.Or(kind(a)-kind(b), cmp.Compare(a.Review.SHA, b.Review.SHA), cmp.Compare(a.Review.TakesBack, b.Review.TakesBack), cmp.Compare(a.AuthorID, b.AuthorID))
		})
		rest = rest[n:]
	}
	return out
}

// standing is what the comments read so far say about the work.
type standing struct {
	ok       bool
	on       []string // the commits of the last oks, "" for one that names none
	accepted []string // the commits with an ok that no back ended
	known    []string // the commits that a report or a verdict named
	rounds   []newCommits
	newest   bson.ObjectID // the newest hand-over, see Review.Report
}

// newCommits is what the reports of one millisecond brought that nobody had named, a list
// for each of them.
type newCommits [][]string

// take reads the comments of one millisecond: the reports, then the oks, then the backs.
func (s *standing) take(comments []*Comment) {
	fresh := s.report(comments)
	var oks []string
	for _, c := range comments {
		if c.Review != nil && c.Review.Accepts() && s.current(c.Review) {
			oks = append(oks, c.Review.SHA)
		}
	}
	if len(oks) > 0 {
		s.accepted, s.known, s.on = append(s.accepted, oks...), append(s.known, oks...), oks
		// What a report brought in this millisecond may be newer than the ok.
		s.ok = !slices.ContainsFunc(oks, s.passed) && !slices.ContainsFunc(fresh, func(sha string) bool { return !hasCommit(oks, sha) })
	}
	for _, c := range comments {
		if c.Review != nil && c.Review.Verdict != ReviewOK && !c.Review.Late && s.current(c.Review) {
			s.back(c.Review)
		}
	}
}

// report starts a round when the reports among comments name commits that nobody had
// named before this millisecond, and returns those.
func (s *standing) report(comments []*Comment) []string {
	var round newCommits
	for _, c := range comments {
		var fresh []string
		for _, sha := range reportedIn(c) {
			if !hasCommit(s.known, sha) {
				fresh = append(fresh, sha)
			}
		}
		if len(fresh) > 0 {
			round = append(round, fresh)
		}
	}
	if len(round) == 0 {
		return nil
	}
	all := slices.Concat(round...)
	s.ok, s.rounds, s.known = false, append(s.rounds, round), append(s.known, all...)
	return all
}

// current: a verdict on a report says nothing once a newer hand-over exists.
func (s *standing) current(r *Review) bool { return !r.ofReport() || r.Report == s.newest }

func (s *standing) back(r *Review) {
	if r.ofReport() { // it is about the report, and no commit loses its ok
		s.ok = false
		return
	}
	s.accepted = slices.DeleteFunc(s.accepted, r.MayBeAbout)
	if r.TakesBack != "" && s.ok && !slices.ContainsFunc(s.on, func(sha string) bool { return sha == "" || r.MayBeAbout(sha) || s.passed(sha) }) {
		return // it takes back an ok on another commit, which the last ones do not need
	}
	s.ok, s.known = false, append(s.known, r.SHA)
}

// passed reports whether other commits may be newer than sha and are not accepted: a later
// round brought them, or another report of the same millisecond that names more than the
// one that brought sha. A commit no report named says nothing about that.
func (s *standing) passed(sha string) bool {
	for i, round := range s.rounds {
		if !hasCommit(slices.Concat(round...), sha) {
			continue
		}
		return i < len(s.rounds)-1 || slices.ContainsFunc(round, func(own []string) bool {
			return hasCommit(own, sha) && slices.ContainsFunc(slices.Concat(round...), func(other string) bool {
				return !hasCommit(own, other) && !hasCommit(s.accepted, other)
			})
		})
	}
	return false
}
