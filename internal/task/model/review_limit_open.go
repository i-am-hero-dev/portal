package model

import (
	"cmp"
	"slices"
	"time"
)

// OpenOnWork is what every back on the work of last still names, blockers first, and the
// tasks that findings of those backs were filed to. A later back of a second reviewer
// says nothing about the points of the first, so the last one alone is not enough.
func OpenOnWork(comments []*Comment, last *Review) (points []ReviewPoint, filedTo []string) {
	for _, c := range comments {
		r := c.Review
		if c.DeletedAt != nil || c.MergedFrom != "" || r == nil || r.Late || r.Verdict != ReviewBack ||
			!sameCommit(r.roundID(), last.roundID()) {
			continue
		}
		for _, p := range r.Points {
			same := func(o ReviewPoint) bool { return o.Severity == p.Severity && o.Where == p.Where && o.What == p.What }
			i := slices.IndexFunc(points, same)
			if i < 0 {
				points = append(points, p)
				continue
			}
			// A later copy may be the one that says it was never fixed, or that rates it likelier.
			points[i].Unfixed = points[i].Unfixed || p.Unfixed
			points[i].Harm = cmp.Or(points[i].Harm, p.Harm)
			if p.Likelihood != "" && (points[i].Likelihood == "" || points[i].Likelihood != LikelyNow && p.Likelihood != LikelyTheoretical) {
				points[i].Likelihood = p.Likelihood
			}
		}
		keys := []string{r.FollowUpTask}
		for _, f := range r.FollowUps {
			keys = append(keys, f.Destination) // a finding that another task covers already
		}
		for _, key := range keys {
			if key != "" && !slices.Contains(filedTo, key) {
				filedTo = append(filedTo, key)
			}
		}
	}
	for i := range points {
		points[i].Unfixed = points[i].Unfixed || onEarlierWork(comments, last, &points[i])
	}
	slices.SortStableFunc(points, func(a, b ReviewPoint) int {
		switch {
		case (a.Severity == SeverityBlocker) == (b.Severity == SeverityBlocker):
			return 0
		case a.Severity == SeverityBlocker:
			return -1
		}
		return 1
	})
	return points, filedTo
}

// onEarlierWork reports whether a back of other work named p already: a reviewer is not always
// told of the back of another model. A shared test text is no proof of the same finding.
func onEarlierWork(comments []*Comment, last *Review, p *ReviewPoint) bool {
	for _, c := range comments {
		r := c.Review
		if r != nil && sameCommit(r.roundID(), last.roundID()) {
			return false // oldest first: what follows is not earlier
		}
		if c.DeletedAt != nil || c.MergedFrom != "" || r == nil || r.Late || r.Verdict != ReviewBack {
			continue
		}
		if slices.ContainsFunc(r.Points, func(o ReviewPoint) bool { return o.sameFinding(p) }) {
			return true
		}
	}
	return false
}

// HoldsLimit reports whether the point keeps the round limit from recommending to accept the
// work: a blocker that stayed unfixed and can happen. It moves no finding: a named harm only
// counts for where a finding may go.
func (p *ReviewPoint) HoldsLimit() bool {
	return p.Severity == SeverityBlocker && p.Unfixed && p.Likelihood != LikelyTheoretical
}

// AddedByReviews is how many scenarios verdicts put on the task in the 24 hours before now:
// those that were stored, not those that a review asked for.
func (t *Task) AddedByReviews(now time.Time) (n int) {
	since := now.Add(-limitDay)
	for i := range t.ScenarioHistory {
		if c := &t.ScenarioHistory[i]; c.Review && c.Action == ScenarioAdded && c.At.After(since) {
			n++
		}
	}
	return n
}

// LacksScenarios reports whether a point of r brings a test that the task does not have yet:
// the verdict is stored first, and its scenarios follow.
func (t *Task) LacksScenarios(r *Review) bool {
	return slices.ContainsFunc(r.Points, func(p ReviewPoint) bool {
		return p.ScenarioID == "" && p.Scenario != "" && t.ScenarioWithText(p.Scenario) == ""
	})
}
