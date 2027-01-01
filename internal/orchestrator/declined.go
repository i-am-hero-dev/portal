package orchestrator

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Session is an open session that works in the project.
type Session struct {
	ID, Name, Machine string
	GoneSince         time.Time // zero while it lives
	Ended             bool      // chosen, but closed or working elsewhere now
	KeyRole           string
	// What its key may not be given; both are also set while the key is not known.
	NoWork, NoReview, KeyUnknown bool
}

// Declined is a task whose session saw the assignment and stopped without taking it.
type Declined struct {
	TaskID    bson.ObjectID
	TaskKey   string
	SessionID string
	taskmodel.Decline
}

// SilentAfter is how long a session that a message reached may show no activity before
// its assignment ends as silent.
const SilentAfter = 15 * time.Minute

// StaleTurnAfter is how old the last event of a turn that did not end may be before a run
// gives the session nothing.
const StaleTurnAfter = 30 * time.Minute

// Silence says why a session gets nothing new from a run.
type Silence struct {
	// Since is its last activity. TaskKey is the task that ended as silent there since, ""
	// when its turn has not ended and it said nothing for StaleTurnAfter.
	Since   time.Time
	TaskKey string
}

// Declines finds them.
type Declines interface {
	// Declined returns the tasks of the project whose session saw the assignment and has
	// done nothing for wait since, without a claim, a hand-over or a question, and those
	// whose session got the message and showed no activity for SilentAfter. next is when
	// to look again for one that is not there yet, zero for none.
	Declined(ctx context.Context, projectID bson.ObjectID, wait time.Duration, at time.Time) (now []Declined, next time.Time, err error)
	// Silent holds those of the sessions that may not be given a task.
	Silent(ctx context.Context, sessionIDs []string, at time.Time) (map[string]*Silence, error)
}

// Seats says who is busy.
type Seats interface {
	// AtWork says which of the sessions work on or review something else than the tasks
	// that they were handed, by the rules of Declines.
	AtWork(ctx context.Context, sessions []string, handed []bson.ObjectID, at time.Time) (map[string]bool, error)
}
