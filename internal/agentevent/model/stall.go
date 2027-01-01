package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Stall is one stall episode: a session that held a task with an open turn
// and went silent. It is also the durable notification: one document per
// (session, last event), so a rerun of the watchdog or a restart finds the
// episode already there and never notifies twice. The session's next event
// moves its LastEventAt past the episode's and closes it.
type Stall struct {
	Recovery string `bson:"recovery,omitempty"`
	// Paused is transient: an offline runner or pending approval delays delivery.
	Paused   bool          `bson:"-" json:"-"`
	RunID    bson.ObjectID `bson:"runID,omitempty"`
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	// OwnerID is who gets the push; "" = the tenant's owner.
	OwnerID   string        `bson:"ownerID,omitempty"`
	SessionID string        `bson:"sessionID"`
	TaskID    bson.ObjectID `bson:"taskID"`
	TaskKey   string        `bson:"taskKey"`
	// LastEventAt is the session's last event when the stall was found; with
	// SessionID it identifies the episode.
	LastEventAt time.Time `bson:"lastEventAt"`
	DetectedAt  time.Time `bson:"detectedAt"`
	// ReopenedAt is when the episode was last opened again after its machine came back:
	// it can be told anew then, although it was found earlier.
	ReopenedAt *time.Time `bson:"reopenedAt,omitempty"`
	// SilentFor is the silence limit that applied, kept for the owner's text.
	SilentFor time.Duration `bson:"silentFor"`
	// ClosedAt is set when the episode ended (an event arrived, the task was
	// released, the session ended).
	ClosedAt *time.Time `bson:"closedAt,omitempty"`
	// ClosedWhy says why a closed episode ended when it was not the session's
	// next event ("" for that), for the owner and for debugging.
	ClosedWhy string `bson:"closedWhy,omitempty"`
	// Notify is "", "sending", "delivering" or "sent": the push claim, taken
	// before the push so two runs never both push. NotifyAt is when "sending"
	// was written: a run that died after it leaves the claim behind, and once
	// it is older than NotifyLease the next run takes it over. "delivering" is
	// written right before the push leaves and is never taken over: from then
	// on the owner may have been told, so nobody pushes the episode again.
	// NotifyToken is unique per claim: marking sent and releasing are
	// conditional on it, so a worker that lost its lease (it was slow, the
	// claim went stale and another run took it over) can neither clear nor
	// overwrite the newer worker's claim.
	Notify      string        `bson:"notify,omitempty"`
	NotifyAt    *time.Time    `bson:"notifyAt,omitempty"`
	NotifyToken bson.ObjectID `bson:"notifyToken,omitempty"`
	// Attempts counts pushes that errored or reached no device; NextTryAt is
	// when the next one may run (backoff), so episodes that keep failing do
	// not occupy every sweep and starve newer ones.
	Attempts  int        `bson:"attempts,omitempty"`
	NextTryAt *time.Time `bson:"nextTryAt,omitempty"`
}

// StallMachineGone is the ClosedWhy of an episode whose machine stopped calling. It is
// the only end that says nothing of the session: a machine that slept comes back, and
// the session on it is as silent as before.
const StallMachineGone = "the session's machine looks gone"

// Retry backoff of a failed push: doubles from RetryBase, capped at RetryMax.
const (
	RetryBase = time.Minute
	RetryMax  = time.Hour
)

// RetryDelay is the wait after the attempts-th failed push (1-based).
func RetryDelay(attempts int) time.Duration {
	d := RetryBase
	for i := 1; i < attempts && d < RetryMax; i++ {
		d *= 2
	}
	return min(d, RetryMax)
}

// NotifyLease is how long a "sending" claim holds before another run may take
// it over: five minutes tells a dead run from a slow one.
const NotifyLease = 5 * time.Minute

// Push states of a Stall.
const (
	NotifySending    = "sending"
	NotifyDelivering = "delivering"
	NotifySent       = "sent"
)

// Told reports whether the owner was told of the episode, or may have been: a
// push that was leaving when its run died counts once the run is given up.
func (st *Stall) Told(now time.Time) bool {
	return st.Notify == NotifySent ||
		st.Notify == NotifyDelivering && st.NotifyAt != nil && st.NotifyAt.Before(now.Add(-NotifyLease))
}

// Over reports whether the episode no longer holds for the stored session:
// the session spoke again, ended, or no longer holds that task.
func (st *Stall) Over(s *Session) bool {
	return s == nil || s.Closed || s.EndedAt != nil || !s.Bound() ||
		*s.TaskID != st.TaskID || s.LastEventAt.After(st.LastEventAt)
}
