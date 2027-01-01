package model

import "time"

// Why a machine that runs test jobs takes no new one now.
const (
	HeldByDisk    = "disk"    // less free space than it keeps
	HeldByJob     = "job"     // an earlier test job cannot be stopped
	HeldByRestart = "restart" // it waits for a restart
	heldByOther   = "other"   // a newer runner says something this hub does not know
)

// helloGap is the longest silence that does not end what a machine said about itself: a
// restart of the runner is shorter.
const helloGap = 10 * time.Minute

// HoldTests stores since when a machine takes no test jobs, by the clock of the hub; r is
// what it said before. The time goes on while the reason changes, and starts again after
// the machine was silent: asleep it held nothing back.
func (s *Status) HoldTests(r *Runner, now time.Time) {
	s.TestsHeldSince = nil
	switch s.TestsHeld {
	case "":
		return
	case HeldByDisk, HeldByJob, HeldByRestart:
	default:
		s.TestsHeld = heldByOther
	}
	s.TestsHeldSince = r.Status.TestsHeldSince
	if s.TestsHeldSince == nil || r.LastSeenAt == nil || now.Sub(*r.LastSeenAt) > helloGap {
		s.TestsHeldSince = &now
	}
}
