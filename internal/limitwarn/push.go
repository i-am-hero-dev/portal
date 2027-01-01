package limitwarn

import (
	"context"
	"time"
)

// ResendEarlierBy is how much sooner the run-out must have moved, since the
// last push of the same window, for the owner to be told again.
const ResendEarlierBy = 12 * time.Hour

// sameWindow is how far two reset times may differ and still be one window:
// the reset a login reports can move by minutes between readings, and the
// next window is a week away.
const sameWindow = 12 * time.Hour

// States of a push record. A record is written as "sending" BEFORE the push and
// moved to "sent" after it: the claim is what makes a push at-most-once, so a
// failure to write the record after a successful send can never repeat it. A
// record left "sending" (the process died between the claim and the mark)
// counts as pushed: a missed push is better than a repeated one.
const (
	StateSending = "sending"
	StateSent    = "sent"
)

// PushState is what was last pushed for one profile of one runner.
type PushState struct {
	// Token is unique to one claim (random, never derived from a time): release
	// and mark match on it alone, so a slow sender can never undo or mark a
	// newer claim, even one made in the same millisecond. A record written
	// before tokens existed has none: it is matched by its state and push time
	// once, and the claim that replaces it writes a token.
	Token     string    `bson:"token,omitempty"`
	State     string    `bson:"state"`
	TenantID  string    `bson:"tenantID"`
	RunnerID  string    `bson:"runnerID"`
	Profile   string    `bson:"profile"`
	ResetsAt  time.Time `bson:"resetsAt"`  // the window it was pushed for
	RunsOutAt time.Time `bson:"runsOutAt"` // the run-out time that was pushed
	PushedAt  time.Time `bson:"pushedAt"`
}

// PushStore keeps the last push of each profile.
type PushStore interface {
	// Get returns the last push, or nil when there is none.
	Get(ctx context.Context, tenantID, runnerID, profile string) (*PushState, error)
	// Claim takes the right to push: it writes next (State "sending", its own
	// Token) in place of prev (what Get returned, nil for none) and reports
	// whether this call won. A record whose Token is no longer prev's, or one
	// inserted meanwhile, makes it false, so two sweeps never both push.
	Claim(ctx context.Context, prev, next *PushState) (bool, error)
	// MarkSent moves a claimed record to "sent". Failing is harmless: the
	// record stays "sending", which counts as pushed.
	MarkSent(ctx context.Context, claimed *PushState) error
	// Release undoes a claim whose push failed, putting prev back (or removing
	// the record when there was none), so the next sweep tries again.
	Release(ctx context.Context, prev, claimed *PushState) error
	EnsureIndexes(ctx context.Context) error
}

// ShouldPush decides whether a warning is pushed now. One push goes out per
// profile per weekly window; it goes out again only when the run-out time
// has moved earlier by at least ResendEarlierBy since the last push. A run-out
// that moved later, or earlier by less, stays quiet.
func ShouldPush(prev *PushState, w *Warning) bool {
	if prev == nil {
		return true
	}
	d := w.ResetsAt.Sub(prev.ResetsAt)
	if d < -sameWindow || d > sameWindow {
		return true // another window: its own push
	}
	return !w.RunsOutAt.After(prev.RunsOutAt.Add(-ResendEarlierBy))
}
