package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

// LimitWait is a stop of the agent at the usage limit of its login. The runner
// holds the session and goes on with it after the reset; no person is needed.
type LimitWait struct {
	At    time.Time `bson:"at"`
	Until time.Time `bson:"until"`
	// EndedAt is when the agent went on; nil = it waits.
	EndedAt *time.Time `bson:"endedAt,omitempty"`
	// Codex: the limit is that of the computer's Codex login, else of a Claude one.
	Codex bool `bson:"codex,omitempty"`
	// EndpointOf is the project whose own model endpoint the run used; nil = the
	// login of its computer.
	EndpointOf *bson.ObjectID `bson:"endpointOf,omitempty"`
	// EndpointBy is the member whose endpoint it is: each has their own.
	EndpointBy string `bson:"endpointBy,omitempty"`
	// OpenedAt: the run had ended, and a later one got through on the same login.
	OpenedAt *time.Time `bson:"openedAt,omitempty"`
	// ReviewUntil is how long the hosted review that this run does was kept for it.
	ReviewUntil time.Time `bson:"reviewUntil,omitempty"`
}

// LoginQueue is what a queued run has to do with the usage limits of the logins.
type LoginQueue struct {
	// ByAgent: an agent asked for the run, not a person.
	ByAgent bool `bson:"byAgent,omitempty" json:"-"`
	// Held: the login it would use on a computer that asked for work is at its limit.
	Held *LimitWait `bson:"held,omitempty" json:"-"`
}

// DefersAtLimit: the run stays queued while the login that it would use is at its
// limit. One that a person asked for starts, and waits by itself.
func (r *Run) DefersAtLimit() bool { return r.Mode == ModeAuto && (r.Scheduled || r.ByAgent) }

// HeldAtLimit: a computer that asked for work could not take the run, as its login
// is at the limit. Another one still may.
func (r *Run) HeldAtLimit(now time.Time) bool {
	return r.State == RunQueued && r.Held != nil && r.Held.Until.After(now)
}

// QueuedSince is when the time of a queued run to be taken began: a login at its
// limit does not use it up.
func (r *Run) QueuedSince() time.Time {
	if r.Held != nil && r.Held.Until.After(r.CreatedAt) {
		return r.Held.Until
	}
	return r.CreatedAt
}

// Login is what a usage limit belongs to: the Claude or Codex login of a
// computer, or the model endpoint of a project.
type Login struct {
	RunnerID   bson.ObjectID
	Codex      bool
	EndpointOf *bson.ObjectID
	EndpointBy string // whose endpoint, with EndpointOf
}

// Fields of the wait in a stored run.
const (
	LimitField        = "limit"
	LimitEndedAtField = LimitField + ".endedAt"
	LimitOpenedField  = LimitField + ".openedAt"
	LimitReviewField  = LimitField + ".reviewUntil"
	HeldField         = "held"
)

// MaxLimitWait is the latest reset a runner may name.
const MaxLimitWait = 9 * 24 * time.Hour

// LimitRetry is how long a limit without a known reset, which ended a run after a
// day of tries, keeps others from its login.
const LimitRetry = 3 * time.Hour

// WaitsForLimit: the agent goes on by itself when its login may be used again.
func (r *Run) WaitsForLimit() bool {
	return r.Limit != nil && r.Limit.EndedAt == nil && r.State == RunRunning && !r.CancelRequested
}

// EndedAtLimit: the run is over because its login was at the limit, not because of
// its work. It does not count as a try.
func (r *Run) EndedAtLimit() bool {
	return r.Limit != nil && r.Limit.EndedAt == nil && (r.State == RunExited || !IsLive(r.State))
}

// MaxNoVerdict is how many hosted runs may end without the answer they were started for.
const MaxNoVerdict = 2

// CountsAsSilent: the run ended by itself, so its missing answer counts to MaxNoVerdict.
func (r *Run) CountsAsSilent() bool {
	return !IsLive(r.State) && !r.CancelRequested && !r.EndedAtLimit() && r.State != RunCancelled
}

// LimitLabel says until when the run waits, or until when it cannot start; "" when
// no limit holds it.
func (r *Run) LimitLabel() string {
	switch {
	case r.WaitsForLimit():
		return "waiting for the limit reset at " + r.Limit.Clock()
	case r.HeldAtLimit(utc.Now()):
		return "waiting for the limit reset at " + r.Held.Clock()
	}
	return ""
}

// Clock is the time of the reset, with its day when that is not the day the wait began.
func (l *LimitWait) Clock() string {
	at, until := l.At.UTC(), l.Until.UTC()
	if at.YearDay() == until.YearDay() && at.Year() == until.Year() {
		return until.Format("15:04 UTC")
	}
	return until.Format("02 Jan 15:04 UTC")
}

// afterLimit moves the start of a time limit to the end of the last wait.
func (r *Run) afterLimit(since time.Time) time.Time {
	if r.Limit != nil && r.Limit.EndedAt != nil && r.Limit.EndedAt.After(since) {
		return *r.Limit.EndedAt
	}
	return since
}
