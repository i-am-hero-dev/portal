package model

import "time"

// WaiterWindow is how recent the waiter's last poll of its Temporal queue
// must be for it to count as up. Workers long-poll and the server stamps each
// poll, so a live waiter is never older than the poll timeout (about a minute).
const WaiterWindow = 2 * time.Minute

// TemporalSampleInterval is the cadence of the background health probe.
const TemporalSampleInterval = time.Minute

// TemporalSample is the most recent observation of the Temporal control plane.
type TemporalSample struct {
	At                  time.Time `bson:"at"`
	Waiter              Waiter    `bson:"waiter"`
	FailedWorkflows     *int64    `bson:"failedWorkflows,omitempty"`
	FailedMagicLinkMail *int64    `bson:"failedMagicLinkMail,omitempty"`
}

// Stale reports whether two or more expected samples were missed.
func (s TemporalSample) Stale(now time.Time) bool {
	return !s.At.IsZero() && now.Sub(s.At) >= 2*TemporalSampleInterval
}

// Waiter is what Temporal says about the waiter, the worker process that runs
// every background job: when anything last polled its queue.
type Waiter struct {
	// Known is false when Temporal could not be asked (no client, or the call
	// failed): the panel then says "unknown", never "down".
	Known bool
	// Pollers is how many workers polled the queue lately.
	Pollers int
	// LastPollAt is the newest poll; nil when nothing polled.
	LastPollAt *time.Time
}

// Up reports whether the waiter polled within WaiterWindow of now.
func (w Waiter) Up(now time.Time) bool {
	return w.Known && w.LastPollAt != nil && now.Sub(*w.LastPollAt) < WaiterWindow
}

// RunnerCounts are the paired machines of every account.
type RunnerCounts struct {
	// Paired is runners not revoked; Online is those that called the hub
	// within runner.OnlineWindow.
	Paired, Online int64
}

// Errors are the failures of the last 24 hours that the system counts itself.
type Errors struct {
	// FailedRuns are agent runs that ended in the failed state.
	FailedRuns int64
	// FailedWorkflows are Temporal workflows that failed or timed out;
	// WorkflowsKnown is false when Temporal could not be asked.
	FailedWorkflows     int64
	WorkflowsKnown      bool
	FailedMagicLinkMail *int64
}

// System is the System panel: is the background worker alive, how many
// runners are connected, what failed in the last 24 hours.
type System struct {
	Now              time.Time
	TemporalSampleAt time.Time
	TemporalStale    bool
	Waiter           Waiter
	Runners          RunnerCounts
	Errors           Errors
}
