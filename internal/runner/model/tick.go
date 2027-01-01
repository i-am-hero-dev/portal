package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Tick is one turn of the session of an orchestrator: what woke it, sent as a
// message. The session is idle between two of them.
type Tick struct {
	// ID names it in the log of the orchestrator. That of the first is the id of the run.
	ID bson.ObjectID `bson:"id"`
	At time.Time     `bson:"at"`
	// FullAt is when its computer last said that it has no free place for the turn.
	FullAt *time.Time `bson:"fullAt,omitempty"`
	// TakenAt is when the agent had the message, EndedAt when its turn ended well.
	TakenAt *time.Time `bson:"takenAt,omitempty"`
	EndedAt *time.Time `bson:"endedAt,omitempty"`
	// LostAt is when the hub gave up the delivery of the message: nothing sends it again.
	LostAt *time.Time `bson:"lostAt,omitempty"`
	// From and To are the positions of its events in the session: after From, up to To.
	From int64 `bson:"from,omitempty"`
	To   int64 `bson:"to,omitempty"`
	// Answer is the end of what the agent said last.
	Answer string `bson:"answer,omitempty"`
	// Watched: the hub keeps the signs of life of this turn. False on one from before that,
	// which only the hour ends.
	Watched bool `bson:"watched,omitempty"`
}

// Since is from when on the agent could take the message.
func (t *Tick) Since() time.Time {
	if t.FullAt != nil && t.FullAt.After(t.At) {
		return *t.FullAt
	}
	return t.At
}

// TickWait is how long the agent may take to read the message of a tick, or to
// end when it is asked to.
const TickWait = 10 * time.Minute

// OrchestratorSession is how old the session of an orchestrator gets before a new
// one takes over: the token of a run lives for 24 hours, and a tick takes up to
// an hour.
const OrchestratorSession = 22 * time.Hour

// Fields of the tick in a stored run.
const (
	TickField        = "orchestrator.tick"
	TickEndedAtField = TickField + ".endedAt"
	FinishAtField    = "orchestrator.finishAt"
	FinishWhyField   = "orchestrator.finishWhy"
)

// WaitsForTick: the session of an orchestrator is live and has nothing to do.
func (r *Run) WaitsForTick() bool {
	return r.State == RunRunning && r.Orchestrator != nil && r.Orchestrator.Tick != nil && r.Orchestrator.Tick.EndedAt != nil
}

// placeWait is how long a word that no place is free holds. The computer repeats
// it about once a minute; after a silence nobody knows what the session does.
const placeWait = 3 * time.Minute

// WaitsForPlace: the session of an orchestrator has its next message, but its
// computer does as many runs as it may, since when.
func (r *Run) WaitsForPlace(now time.Time) (since time.Time, waits bool) {
	if r.State != RunRunning || r.CancelRequested || r.Orchestrator == nil || r.Orchestrator.FinishAt != nil {
		return time.Time{}, false
	}
	t := r.Orchestrator.Tick
	if t == nil || t.TakenAt != nil || t.EndedAt != nil || t.FullAt == nil || now.Sub(*t.FullAt) >= placeWait {
		return time.Time{}, false
	}
	return t.At, true
}

// WhyTimedOut says what iamhero stopped the run for.
func (r *Run) WhyTimedOut() string {
	job := r.Orchestrator
	switch {
	case job.Silent:
		return OrchestratorSilent
	case job.FinishAt != nil:
		return "Stopped by iamhero: its session did not end in 10 minutes when it was asked to"
	case job.Tick != nil && job.Tick.ID != r.ID && job.Tick.TakenAt == nil:
		return "Stopped by iamhero: its agent did not take the next message in 10 minutes"
	}
	return OrchestratorTimedOut
}
