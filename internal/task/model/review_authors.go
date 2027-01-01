package model

import (
	"slices"
	"time"
)

// Authors are the actor ids of everybody whose work a review of the task judges
// now: who held a claim on it or handed it over since the last "back", or since
// the start. Until somebody takes the task again after a "back" the refused work
// is what there is, so its authors stay. comments are the task's, in any order;
// same says whether two actor ids are one session.
//
// A "back" starts a new round only when somebody else gave it: otherwise an
// author could send the work back and then accept it. One from a reviewer that
// iamhero does not know may be the author's own, so it starts none either, nor does one that was set aside.
func Authors(t *Task, comments []*Comment, same func(a, b string) bool) []string {
	// kept go on into the next round: they held the task over a "back".
	var authors, holding, kept, merged []string
	is := func(list []string, id string) bool {
		return slices.ContainsFunc(list, func(o string) bool { return same(o, id) })
	}
	refused := false
	worked := func(id string) {
		if refused {
			authors, kept, refused = kept, nil, false
		}
		authors = append(authors, id)
	}
	claimed := func(id string) {
		worked(id)
		// One claim at a time: an earlier one had expired. When it did is not
		// stored, so a claim nobody released counts as held until the next one.
		holding = []string{id}
	}
	type step struct {
		at time.Time
		do func()
	}
	var steps []step
	// ClaimStarts has every claim. The log repeats them, which changes nothing, and
	// has the releases and the claims from before ClaimStarts existed. It comes
	// second, so that of two events of one moment a release is the later one. A
	// release the log no longer has makes a claim look held for longer, which
	// refuses more, not less.
	for i := range t.ClaimStarts {
		c := &t.ClaimStarts[i]
		steps = append(steps, step{c.At, func() { claimed(c.ByID) }})
	}
	if c := t.Claim; c != nil {
		steps = append(steps, step{c.ClaimedAt, func() { claimed(c.ActorID) }})
	}
	for i := range t.ClaimLog {
		e := &t.ClaimLog[i]
		steps = append(steps, step{e.At, func() {
			if e.Action == ClaimActionReleased {
				holding = nil
				return
			}
			claimed(e.ByID)
		}})
	}
	for _, c := range comments {
		switch {
		case c.Report != nil && c.Report.State == ReportReadyForReview && c.MergedFrom != "":
			merged = append(merged, handedOverBy(c)) // part of the work now, but no new round of it
		case c.Report != nil && c.Report.State == ReportReadyForReview:
			steps = append(steps, step{c.CreatedAt, func() { worked(handedOverBy(c)) }})
		case c.MergedFrom != "": // a verdict about another task, whose work is now part of this one
		case c.Review != nil && c.Review.Verdict == ReviewBack && !c.Review.ReviewerUnknown && !c.Review.Foreign:
			steps = append(steps, step{c.CreatedAt, func() {
				if !is(authors, c.AuthorID) {
					refused, kept = true, append(kept, holding...)
				}
			}})
		}
	}
	slices.SortStableFunc(steps, func(a, b step) int { return a.at.Compare(b.at) })
	for _, s := range steps {
		s.do()
	}
	authors = append(authors, merged...)
	slices.Sort(authors)
	return slices.Compact(authors)
}

func handedOverBy(c *Comment) string {
	if c.Report.HolderID != "" {
		return c.Report.HolderID
	}
	return c.AuthorID
}
