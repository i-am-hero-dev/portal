package orchestrator

import (
	"time"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// Result is how a run went, as the runner domain stores it.
type Result struct {
	Live   bool
	Failed string   // why it failed, "" when it did not
	USD    float64  // its price so far
	Floor  bool     // USD is a lower bound
	Models []string // that answered
	Mine   bool     // it is of the person in ctx, who alone can open its session
}

// TurnOver: its last turn ended, also when the session is ending now.
func (l *LiveRun) TurnOver() bool { return l.Tick != nil && l.Tick.EndedAt != nil }

// OfTick is what of the result of its session belongs to one tick.
func (r Result) OfTick(t *model.Run) Result {
	switch {
	case t.Done: // the session went on
		r.Live, r.Failed, r.USD = false, "", t.USD
	case !t.Session.IsZero():
		r.USD = max(0, r.USD-t.FromUSD)
	}
	return r
}

// LoggedRun is a line of the log on the card.
type LoggedRun struct {
	model.Run
	Result
	Gone bool // the run itself is not stored any more: its price is not known
}

// LiveRun is how the orchestrator's live run is doing.
type LiveRun struct {
	Machine  string // "" while no computer took it
	Stopping bool   // Stop was pressed or its time is up, its computer has not answered yet
	Ended    bool   // its agent has ended, the run is about to close: nothing is left to stop
	Others   bool   // it is on a computer of another member, who alone can stop it
	OwnerID  string // that member, or the person in ctx
	// Tick is the last turn it was given, nil on a run that ends with its turn.
	Tick *runnermodel.Tick
	// Idle: that turn is over and the session waits for the next one. Finishing:
	// it was asked to end.
	Idle, Finishing bool
	// FinishWhy is why a new session takes over, as the end was asked; "" when none does.
	FinishWhy string
	// NoPlaceSince: that turn has not begun, because its computer does as many
	// runs as it may; since the turn was sent. Zero = it does not wait for that.
	NoPlaceSince time.Time
	High         int64   // the position of its last event
	USD          float64 // what it cost so far
}
