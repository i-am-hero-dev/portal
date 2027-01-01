package tasktier

import "time"

// What a Change records. A task keeps three kinds of value: the predictor's
// first guess, the diff's result (the truth) and the owner's decision.
const (
	KindPredicted = "predicted"
	KindActual    = "actual"
	KindOwner     = "owner"
)

// ActualState says how far the actual tier is computed. An empty state reads
// as pending: a task nobody has looked at yet.
const (
	// StatePending: not computed yet.
	StatePending = "pending"
	// StateComplete: the full diff was read; the name set may be empty.
	StateComplete = "complete"
	// StateUnavailable: the diff could not be read in full (GitHub down,
	// pagination cut short, a repo of the task not readable). Not the same as
	// an empty diff, and never treated as one.
	StateUnavailable = "unavailable"
	// StateNotApplicable: the task has no code (no commits, no PR).
	StateNotApplicable = "not_applicable"
)

// Who made a change, as recorded in the history.
const (
	ByUser   = "user"
	ByAgent  = "agent"
	BySystem = "system"
)

// Actual is the tier set computed from the diff.
type Actual struct {
	State string `json:"state" bson:"state"`
	// Names are the tiers the changed files fall into; meaningful only when
	// State is complete.
	Names []string `json:"names,omitempty" bson:"names,omitempty"`
	// SHAs are the head commits the diff was read at, one per repo.
	SHAs []string `json:"shas,omitempty" bson:"shas,omitempty"`
	// Version is the tier set version the names were computed under.
	Version    string    `json:"version,omitempty" bson:"version,omitempty"`
	ComputedAt time.Time `json:"computed_at,omitzero" bson:"computedAt,omitempty"`
	// Gen names the hand-over this actual belongs to: each move into review
	// writes a pending actual with a fresh Gen, and only the read started for
	// that Gen may complete it, once. A retried read cannot add a second
	// history entry, and a slow read of an earlier hand-over cannot overwrite
	// the newer one. Empty for an actual written outside a hand-over.
	Gen string `json:"-" bson:"gen,omitempty"`
}

// WaitsForRead reports whether the actual was explicitly marked pending or
// unavailable by a hand-over, as opposed to never having been computed. Only
// the explicit marks keep an agent from closing the task before its diff is
// judged.
func (a Actual) WaitsForRead() bool {
	return a.State == StatePending || a.State == StateUnavailable
}

// StateOrPending returns the state, reading an empty one as pending.
func (a Actual) StateOrPending() string {
	if a.State == "" {
		return StatePending
	}
	return a.State
}

// Change is one history entry. It is written for every change of a value,
// and also when the names stay the same but the sha or the set version moved.
type Change struct {
	Kind string `json:"kind" bson:"kind"`
	// Names is the new value: one name (or none, a cleared value) for
	// predicted and owner, the whole set for actual.
	Names []string `json:"names,omitempty" bson:"names,omitempty"`
	// State is the actual state, for KindActual.
	State  string `json:"state,omitempty" bson:"state,omitempty"`
	By     string `json:"by" bson:"by"`
	ByName string `json:"by_name,omitempty" bson:"byName,omitempty"`
	// At is when the change was made.
	At     time.Time `json:"at" bson:"at"`
	Reason string    `json:"reason,omitempty" bson:"reason,omitempty"`
	// Source and Version name the tier set in force at that moment.
	Source  string   `json:"source,omitempty" bson:"source,omitempty"`
	Version string   `json:"version,omitempty" bson:"version,omitempty"`
	SHAs    []string `json:"shas,omitempty" bson:"shas,omitempty"`
}

// Values is everything a task stores about its tier. The task keeps it as one
// optional sub-document; nil means nothing was ever written.
type Values struct {
	// Predicted is one name, from the predictor; empty = none.
	Predicted string `json:"predicted,omitempty" bson:"predicted,omitempty"`
	// PredictedGen is the id of the prediction run that wrote Predicted. A run
	// writes only over an older one, so a slow run cannot undo a newer one.
	PredictedGen string `json:"-" bson:"predictedGen,omitempty"`
	// PredictedByReader: Predicted is the correction of the reader of a text. It is
	// about that text only, so it lets no task out unread (see TierBeforeWork).
	PredictedByReader bool `json:"-" bson:"predictedByReader,omitempty"`
	// StartedGen is the id of the newest prediction run started for the task.
	// Only that run may write Predicted, so a run that started earlier and is
	// still applying cannot land after a newer one has started.
	StartedGen string `json:"-" bson:"startedGen,omitempty"`
	// Owner is one name, the owner's decision; empty = none. It outranks the
	// others and is kept across new commits.
	Owner   string   `json:"owner,omitempty" bson:"owner,omitempty"`
	Actual  Actual   `json:"actual" bson:"actual"`
	History []Change `json:"history,omitempty" bson:"history,omitempty"`
}
