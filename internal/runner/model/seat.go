package model

import (
	"slices"
	"time"
)

// SeatOf is the machine the person works at: the one they chose in Settings →
// Runners. With one paired machine there is no other to mix it up with, so it
// is theirs without a choice. nil: several machines and none chosen. The hub
// cannot find this out: a browser does not say which computer it runs on.
func SeatOf(person string, active []*Runner) *Runner {
	if person == "" {
		return nil
	}
	for _, m := range active {
		if slices.Contains(m.Seats, person) {
			return m
		}
	}
	if len(active) == 1 {
		return active[0]
	}
	return nil
}

// HasTerminal: the machine reported that herdr works on it.
func (r *Runner) HasTerminal() bool {
	for _, c := range r.Status.Doctor {
		if c.Name == "herdr" {
			return c.Level == CheckOK
		}
	}
	return false
}

// Refusal is why a person cannot take over a hosted session.
type Refusal struct {
	Why string
	// Choice names the step in Settings → Runners that would change it, ""
	// when none would.
	Choice string
}

// NotTakenOver starts the reason of a take over that was refused.
const NotTakenOver = "not taken over: "

// HandOffRefusal says why person cannot continue the hosted session r by hand
// now, nil when they can. The conversation is only on the machine that ran it
// and opens there in herdr, so that has to be the computer the person works
// at. person is "" for a token and for a sign-in limited to some areas.
// active are the paired machines.
func HandOffRefusal(r *Run, person string, active []*Runner, now time.Time) *Refusal {
	if person == "" {
		return &Refusal{Why: "that needs a sign-in without an area limit"}
	}
	var m *Runner
	for _, a := range active {
		if r.RunnerID != nil && a.ID == *r.RunnerID {
			m = a
		}
	}
	const only = "its conversation is only on "
	switch {
	case m == nil:
		return &Refusal{Why: only + r.RunnerName + ", which is not paired any more. Start a new run instead"}
	case r.State == RunOffline || !m.Online(now):
		return &Refusal{Why: only + m.Name + ", which is offline. Start the runner there, then try again"}
	case !m.HasTerminal():
		return &Refusal{Why: only + m.Name + ", where herdr does not work. Run iamhero doctor there to see why"}
	}
	seat := SeatOf(person, active)
	if seat == nil {
		return &Refusal{Why: only + m.Name + ", and you have not said yet which computer is yours", Choice: "Choose your computer"}
	}
	if seat.ID != m.ID {
		return &Refusal{Why: only + m.Name + ", and your computer is set to " + seat.Name, Choice: "Change your computer"}
	}
	return nil
}
