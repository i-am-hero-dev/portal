package orchestrator

import (
	"context"
	"time"

	"iamhero.dev/internal/orchestrator/model"
)

const (
	// MaxSlots is the most tasks a session can ask for at once.
	MaxSlots = 5
	// AskAgain is how long a session that asked for work and got none waits before it
	// asks anew: each new ask starts a run, and one in a loop would start them all day.
	AskAgain = 10 * time.Minute
)

// Asks keeps which sessions asked for work. Events reads them.
type Asks interface {
	// Using returns the settings of the tenant that list the session, for tasks or for
	// reviews, also those that are off or paused.
	Using(ctx context.Context, sessionID string) ([]model.Settings, error)
	// Last returns the ask of the session, nil when it has none.
	Last(ctx context.Context, sessionID string) (*model.Ask, error)
	// Told: a run that finished its turn was told of the ask.
	Told(ctx context.Context, a *model.Ask) (bool, error)
	// Refused: the session gave handed-out work back since the ask.
	Refused(ctx context.Context, a *model.Ask) (bool, error)
	// Got counts the tasks that the session got since the ask.
	Got(ctx context.Context, a *model.Ask, at time.Time) (int, error)
	// Put stores a in the place of old, the ask that was read, nil for none. It returns the
	// one in force: when another call was first, that is the one of the other call.
	Put(ctx context.Context, old, a *model.Ask) (*model.Ask, error)
}

// Asked is a request for work that is in the queue of an orchestrator.
type Asked struct {
	ProjectKey string
	Slots      int
	At         time.Time
	// Earlier: it is the one that the session made before.
	Earlier bool
}
