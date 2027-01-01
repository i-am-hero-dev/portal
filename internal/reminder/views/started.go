package views

import (
	remindermodel "iamhero.dev/internal/reminder/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// Outcomes of a message that started a session, once its run was taken.
const (
	statusRunning = "session running"
	statusEnded   = "session ended"
	statusFailed  = "session failed"
	statusStopped = "start cancelled" // stopped before a machine took it
)

// NewStartedItem is NewItem for a message that started run r: it shows how the
// run is going, with a link to its session page. Without a run (nil), or while
// it is queued, the row is the plain one.
func NewStartedItem(m *remindermodel.Reminder, r *runnermodel.Run) Item {
	it := NewItem(m)
	if r == nil || r.State == runnermodel.RunQueued {
		return it
	}
	switch r.State {
	case runnermodel.RunExited, runnermodel.RunCleaned:
		it.Status = statusEnded
	case runnermodel.RunFailed:
		it.Status = statusFailed
	case runnermodel.RunCancelled:
		it.Status = statusStopped
	default:
		it.Status = statusRunning
	}
	if r.State == runnermodel.RunFailed && r.Reason != "" {
		it.Detail += " · " + r.Reason
	}
	// The same rule as the Session button under Runs: no page before a
	// machine took the run, and none for another member's session.
	if r.LeaseEpoch > 0 || r.KeeperSession {
		it.RunURL = "/runner-sessions/" + r.ID.Hex()
	}
	return it
}
