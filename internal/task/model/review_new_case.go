package model

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// settleNewCases moves every point above a nit that does not send the task back
// (sendsBackIn) to the follow-ups, whatever its severity: one more rare order would
// otherwise send the task back in every round. A back with no such point left is an ok
// then. The points have passed cleanPoints. A second call changes nothing.
func (r *Review) settleNewCases() error {
	given := slices.Clone(r.FollowUps) // as the reviewer sent them
	moved := false
	kept := make([]ReviewPoint, 0, len(r.Points))
	for i, p := range r.Points {
		filed := slices.ContainsFunc(given, func(f ReviewPoint) bool { return f.sameFinding(&p) })
		if p.NewCase && p.hard() {
			return fmt.Errorf("point %d: lost data, a security hole, a broken main, a merge or deploy without an ok, or a regression is no new case. Post it as a point without new_case. Nothing was stored", i+1)
		}
		if p.NewCase && p.Unfixed {
			return fmt.Errorf("point %d: a point that an earlier back named and that is still open is no new case. Post it without new_case, and a new case of it as a finding of its own without unfixed. Nothing was stored", i+1)
		}
		if filed && p.sendsBackIn(r.Round) {
			return fmt.Errorf("point %d: it is still open (unfixed) and also a follow-up. When it still has to be fixed, post it as a point only; when it is fixed, only what is new goes to follow_ups. Nothing was stored", i+1)
		}
		if p.NewCase && slices.ContainsFunc(r.Points, func(o ReviewPoint) bool { return !o.NewCase && o.sameFinding(&p) }) {
			return fmt.Errorf("point %d: the same finding is among the points with new_case and without it. Post it once: without new_case when it has to be fixed. Nothing was stored", i+1)
		}
		if !p.NewCase && !filed && (p.Severity == SeverityNit || p.keepsBack(r.Round)) {
			kept = append(kept, p)
			continue
		}
		moved = true
		// A rare copy of a point that stays is that point: filed too, a second pass refuses it.
		if !filed && slices.ContainsFunc(r.Points, func(o ReviewPoint) bool { return !o.NewCase && o.keepsBack(r.Round) && o.sameFinding(&p) }) {
			continue
		}
		i := slices.IndexFunc(r.FollowUps, func(f ReviewPoint) bool { return f.sameFinding(&p) })
		if i < 0 {
			r.FollowUps = append(r.FollowUps, p)
		} else if f := &r.FollowUps[i]; f.Scenario == "" && f.ScenarioID == "" && f.NoTest == "" {
			f.Scenario, f.ScenarioID, f.NoTest = p.Scenario, p.ScenarioID, p.NoTest
		}
	}
	for i := range r.FollowUps {
		r.FollowUps[i].NewCase = false // it is among them, that says it
	}
	if moved {
		r.Points, r.NewCases = kept, true
	}
	for i := range r.Points {
		r.Points[i].CoveredBy = "" // a point that stays is fixed here, whatever else covers it
	}
	if !moved {
		return nil
	}
	if r.Verdict == ReviewBack && !slices.ContainsFunc(kept, func(p ReviewPoint) bool { return p.keepsBack(r.Round) }) {
		r.Verdict, r.WaitsFor, r.WasBack = ReviewOK, nil, true
	}
	return nil
}

// Turned reports whether the reviewer sent a back that is an ok now, because all it had
// against the work are new cases.
func (r *Review) Turned() bool { return r.WasBack }

// LeftBack reports whether such an ok is a record beside the back of another reviewer.
func (r *Review) LeftBack() bool { return r.leftBack }

// LeavesBack makes such an ok a record beside the back that the commit sha has from
// another reviewer, and reports whether it did: the reviewer never said that the points
// of that one are settled. sha "" is any commit. One that was set aside is compared with
// all that the release reads of the commit. author is who gives r; comments are oldest first.
func (r *Review) LeavesBack(comments []*Comment, sha, author string) bool {
	if !r.WasBack && !r.limited() {
		return false
	}
	for _, c := range slices.Backward(inOrder(comments)) {
		o := c.Review
		switch {
		case o == nil, c.ImportedVerdict(), o.Verdict == ReviewOK && o.ReviewerUnknown:
			continue
		case r.Foreign && (sha == "" || !strings.EqualFold(cmp.Or(o.SHA, o.About), sha)):
			continue
		case !r.Foreign && (o.Late || sha != "" && !o.MayBeAbout(sha)):
			continue
		}
		r.leftBack = o.Verdict == ReviewBack && c.AuthorID != author
		r.Late = r.Late || r.leftBack
		r.BackStays = r.BackStays || r.leftBack
		return r.leftBack
	}
	return false
}

// limited is an ok that the round limit asks for: its shoulds are follow-ups, so it says
// nothing against the back that another reviewer has on the commit.
func (r *Review) limited() bool {
	return r.Verdict == ReviewOK && r.Round >= BlockerFromRound && r.Again == "" &&
		slices.ContainsFunc(r.FollowUps, func(p ReviewPoint) bool { return p.Severity == SeverityShould })
}

// sameFinding reports whether both say the same about the same place.
func (p *ReviewPoint) sameFinding(o *ReviewPoint) bool {
	return strings.EqualFold(p.Where, o.Where) && strings.EqualFold(p.What, o.What)
}
