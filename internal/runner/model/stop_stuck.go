package model

import "time"

// StopFailuresShown is how many task stop checks in a row must fail before
// the owner is told. One or two are usually a short database outage that the
// next check, at most 30 seconds later, gets past on its own.
const StopFailuresShown = 3

// StopFailuresField is the run's counter of failed stop checks in a row.
const StopFailuresField = "stopFailures"

// What the owner reads on the run and in the push. It is not a keeper issue:
// those offer Retry, and a keeper issue also changes how the session is
// stopped. The label sits in a chip that never wraps, so it stays short.
const (
	StopStuckLabel  = "needs you: stop failing"
	StopStuckReason = "iamhero could not stop this session or take back its access. It tries again every 30 seconds; if this stays, end the session on its machine."
)

// StopIgnoredAfter is how long a session may still run before the owner is told:
// a stopped one after its stop, a silent one after its task was deleted.
const StopIgnoredAfter = 5 * time.Minute

// StopIgnoredReason is told when the stop was sent and nothing came of it.
const StopIgnoredReason = "The task was deleted, but its session does not react to the stop and still runs. End it on its machine."

// StopIgnored reports whether the live run of a task deleted at that time is
// silent and has not ended since.
func (r *Run) StopIgnored(deleted, now time.Time) bool {
	return IsLive(r.State) && r.KeeperIssue == "" && r.Hosted.Episode > 0 && !r.CancelRequested && now.Sub(deleted) >= StopIgnoredAfter
}

// InterruptLimit is how long a task stop waits for the session to take its
// interrupt. After it the runner is told to end the process.
const InterruptLimit = time.Minute

// TaskStopAtField is when the task stop was asked for.
const TaskStopAtField = "taskStopAt"

// StopNotEndedReason is told when ending the process did not work either.
const StopNotEndedReason = "The session was told to stop, but it still runs. End it on its machine."

// InterruptIgnored reports whether a task stop still waits for its interrupt
// after the limit. The runner must have been heard from since: a machine that is
// gone cannot end anything, and its run is kept until it returns or expires.
func (r *Run) InterruptIgnored(now time.Time) bool {
	if !IsLive(r.State) || r.State == RunOffline || !r.TaskStop || r.CancelRequested || r.TaskStopAt == nil || r.LastBeatAt == nil {
		return false
	}
	limit := r.TaskStopAt.Add(InterruptLimit)
	return !now.Before(limit) && !r.LastBeatAt.Before(limit)
}

// StopNotEnded reports whether a stopped session still runs long after its
// process should have been ended. An exited or offline one does not run.
func (r *Run) StopNotEnded(now time.Time) bool {
	return IsLive(r.State) && r.State != RunExited && r.State != RunOffline &&
		r.TaskStop && r.TaskStopAt != nil && now.Sub(*r.TaskStopAt) >= StopIgnoredAfter
}

// StopStuck reports whether the live run's task stop keeps failing.
func (r *Run) StopStuck() bool {
	return IsLive(r.State) && r.StopFailures >= StopFailuresShown
}
