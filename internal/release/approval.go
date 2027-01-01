package release

import (
	"slices"
	"time"

	"iamhero.dev/internal/release/model"
)

// An approval that a person gave stands until a person withdraws it, whatever a later
// review says: they decided to ship the work as it is. That of an agent, an
// orchestrator run, gives way to a later review that sent the work back.

// stands reports whether an approval of a person lets the commit at i ship in a
// release of j, as far as this task is concerned: one of the commit itself, or one on
// the page of the task at a commit that is built on it. "" is any task.
func (r *reviews) stands(key string, i, j int) bool {
	if a := r.approvals[i]; a != nil && !a.OfAgent() {
		return true
	}
	for _, c := range r.covers[i] {
		if c.Stands && c.pos <= j && (key == "" || c.TaskKey == key) {
			return true
		}
	}
	return false
}

// outranks: of two approvals of one commit m is the one that decides.
func outranks(m, have *model.Mark) bool {
	if m.Kind == model.KindApproval && m.OfAgent() != have.OfAgent() {
		return !m.OfAgent()
	}
	return m.At.After(have.At)
}

// Approval is one open approval of a commit and what became of it.
type Approval struct {
	*model.Mark
	// Back is the review that sent the commit back after the approval, nil without one.
	// It ended that of an agent for good. Over that of a person it is there only while
	// no ok answers it.
	Back *Verdict
	// Accepted: a later ok answers Back at this commit, and nothing else holds it: it
	// ships on its reviews. False too when another approval is in force.
	Accepted bool
	// Answered: a later ok answers Back, at another commit. So it helps only a release
	// that has both.
	Answered bool
	// Earlier: it is about a task whose work no review sent back since, so it still
	// covers the earlier commits of that task.
	Earlier bool
	// NotShipped: nothing of the commit is deployed, so no review holds it.
	NotShipped bool
}

// approvalsOf are all open approvals of the commit at i.
func (r *reviews) approvalsOf(i int) []Approval {
	out := make([]Approval, 0, len(r.approved[i]))
	last := len(r.tasks) - 1
	for _, m := range r.approved[i] {
		a := Approval{Mark: m, NotShipped: r.line.Commits[i].ShipsNothing(), Back: r.sentBackSince(m, r.tasks[i], i, last)}
		if m.OfAgent() {
			open := a.Back != nil
			if a.Back = r.endedBy(m, r.tasks[i], i, last); a.Back == nil {
				a.Back = r.endedBy(m, r.tasks[i], i, i)
			}
			here := r.sentBackSince(m, r.tasks[i], i, i) == nil
			a.Accepted = a.Back != nil && here && !r.inForce(i, i) && !r.stands("", i, i) && r.block(i, i) == nil
			a.Answered = a.Back != nil && !here && !open
		}
		a.Earlier = m.TaskKey != "" && r.endedBy(m, []string{m.TaskKey}, i, i) == nil
		out = append(out, a)
	}
	return out
}

// endedBy is the newest review of these tasks that sent the commit at i back after the
// approval, as things were when it was given: an ok that came later lets the commit ship
// by itself and does not bring the approval back. j is as in sentBackSince.
func (r *reviews) endedBy(m *model.Mark, tasks []string, i, j int) *Verdict {
	if r.line.Commits[i].ShipsNothing() {
		return nil
	}
	var out *Verdict
	note := func(v *Verdict) {
		if v.At.After(m.At) && (out == nil || v.At.After(out.At)) {
			out = v
		}
	}
	if r.isAlone(i) {
		for _, c := range r.covers[i] {
			if !c.OK {
				note(c.Verdict)
			}
		}
		return out
	}
	for _, key := range tasks {
		for k := range r.backs[key] {
			b := &r.backs[key][k]
			if b.CommitOnly && b.pos != i {
				continue
			}
			if !slices.ContainsFunc(r.covers[i], func(c cover) bool {
				return c.TaskKey == key && c.OK && !c.Void() && c.pos <= j && given(m, r, &c) && !c.At.After(b.At) && b.spares[c.pos]
			}) {
				note(b.Verdict)
			}
		}
	}
	return out
}

// inForce: the commit at i has an approval that no review ended, in a release of j.
func (r *reviews) inForce(i, j int) bool {
	a := r.approvals[i]
	return a != nil && (!a.OfAgent() || r.endedBy(a, r.tasks[i], i, j) == nil)
}

// given: the verdict is a review, or the approval m itself on the page of a task. Other
// approvals have no say in what became of m.
func given(m *model.Mark, r *reviews, c *cover) bool {
	return !c.Owner || c.TaskKey == m.TaskKey && c.At.Equal(m.At) && r.find(c.SHA) == r.find(m.SHA)
}

// sentBackSince is the newest review of these tasks that keeps the commit at i from a
// release of j and came after the approval, nil without one. Other approvals have no
// say in it: that one of them lets the commit ship does not bring this one back. What it
// accepted itself stays accepted when the review is about later work, see findSpared.
func (r *reviews) sentBackSince(m *model.Mark, tasks []string, i, j int) *Verdict {
	if r.line.Commits[i].ShipsNothing() {
		return nil
	}
	given := func(c *cover) bool { return given(m, r, c) }
	var out *Verdict
	note := func(v *Verdict) {
		if v != nil && !v.OK && v.At.After(m.At) && (out == nil || v.At.After(out.At)) {
			out = v
		}
	}
	if r.isAlone(i) {
		note(r.newestAloneOf(i, j, given))
		return out
	}
	for _, key := range tasks {
		if v := r.newestOf(key, i, j, given); v != nil && !r.addsNothingTo(key, i, v) {
			note(v)
		}
	}
	return out
}

// saysEnded says in the reason why the commit at i is held that the approval it has does
// not help, "" when it has none or that one is in force.
func (r *reviews) saysEnded(i, j int) string {
	a := r.approvals[i]
	if a == nil || r.inForce(i, j) {
		return ""
	}
	v := r.endedBy(a, r.tasks[i], i, j)
	return ". The \"back\" of " + v.TaskKey + " at " + utcMinute(v.At) + " cancelled the approval that an agent gave at " + utcMinute(a.At)
}

// ApprovalCounts reports whether the approval lets its commit ship as far as people are
// concerned, and why. known is false for a mark that is no open approval of a commit
// after production.
func (s *State) ApprovalCounts(m *model.Mark) (counts bool, why string, known bool) {
	st := s.Standing(m.SHA)
	if st == nil {
		return false, "", false
	}
	for k := range st.Approvals {
		if a := &st.Approvals[k]; a.ID == m.ID {
			counts, why = a.counts(st.Hold != nil)
			return counts, why, true
		}
	}
	return false, "", false
}

func (a *Approval) counts(hold bool) (counts bool, why string) {
	switch {
	case a.Lapsed():
		why = "Does not count any more: a later review sent " + a.back() + ". That cancels the approval of an agent."
		if a.Accepted {
			why += " A later ok answers that review: the commit may ship on that ok, not on this approval."
		}
		if a.Answered {
			why += " An ok that came after it helps only a release that has the commit of that ok too."
		}
		if a.Earlier {
			why += " It still covers the earlier commits of " + a.TaskKey + " that this one is built on."
		}
		return false, why
	case hold:
		return false, "Does not count while the commit is on hold."
	case a.Back != nil:
		return true, "Still counts, although a later review sent " + a.back() + ". The approval of a person stays until it is withdrawn."
	case a.NotShipped:
		return true, "Counts, but nothing of this commit is deployed, so it needs no approval."
	case a.OfAgent():
		return true, "Counts. A later review that sends the commit back would cancel it: an agent gave it."
	}
	return true, "Counts until it is withdrawn: a person gave it."
}

// back names the review that sent the commit back.
func (a *Approval) back() string {
	at := utcMinute(a.Back.At)
	if sha := a.Back.SHA; sha != "" {
		at = sha[:min(8, len(sha))] + ", " + at
	}
	return a.Back.TaskKey + " back (" + at + ")"
}

// Lapsed: an agent gave it and a later review sent the commit back.
func (a *Approval) Lapsed() bool { return a.OfAgent() && a.Back != nil }

// Lapsed: the commit has approvals, and later reviews cancelled all of them.
func (s *Standing) Lapsed() bool {
	return len(s.Approvals) > 0 && !slices.ContainsFunc(s.Approvals, func(a Approval) bool { return !a.Lapsed() })
}

// Approved: the commit has an approval that no review cancelled.
func (s *Standing) Approved() bool { return s.Approval != nil && !s.Lapsed() }

func utcMinute(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
