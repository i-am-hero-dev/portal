package model

import (
	"fmt"
	"slices"
	"strings"
)

// CheckShoulds is what review_task asks beside Normalize, with Round set, of the review as
// it was given. Older runners post on other paths, where Normalize routes what it gets.
func (r *Review) CheckShoulds() error {
	is := func(p ReviewPoint, severity string) bool { return strings.TrimSpace(p.Severity) == severity }
	for _, list := range []struct {
		name   string
		points []ReviewPoint
	}{{"point", r.Points}, {"follow_up", r.FollowUps}} {
		for i, p := range list.points {
			if is(p, SeverityShould) && strings.TrimSpace(p.Reached) == "" {
				return fmt.Errorf("%s %d: a should says in reached how a user or production gets there and what they see. Without that it is no should: make it a nit, or name it in checked. Nothing was stored", list.name, i+1)
			}
		}
	}
	if r.Verdict != ReviewBack || r.Round < BlockerFromRound || slices.ContainsFunc(r.Points, func(p ReviewPoint) bool { return is(p, SeverityBlocker) }) {
		return nil
	}
	if slices.ContainsFunc(r.Points, func(p ReviewPoint) bool {
		p.Harm, p.What = strings.TrimSpace(p.Harm), strings.TrimSpace(p.What)
		return !is(p, SeverityNit) || p.hard()
	}) {
		return fmt.Errorf("this is review number %d of the task: from the second on only a blocker sends it back (lost data, a security hole, a broken main, an unreviewed merge and a Regression: are blockers: give them that severity, and their harm or label, else a rare one stays a follow-up). Nothing was stored: post an ok with the other points in follow_ups", r.Round)
	}
	return nil
}
