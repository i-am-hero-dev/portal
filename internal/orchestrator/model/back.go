package model

import "time"

// AuthorState says what a run can expect of the author of a commit.
type AuthorState string

// Author states.
const (
	AuthorFree AuthorState = "free"
	AuthorBusy AuthorState = "busy"
	// AuthorGone: it ended, was out of reach and silent for a while, or gets no tasks
	// in the project.
	AuthorGone AuthorState = "gone"
)

// Back is a task that a review sent back, and the session that wrote the commit.
type Back struct {
	SessionID string    // "" when nobody knows whose commit it was
	At        time.Time // of the verdict
	State     AuthorState
	// Declined: since the back the author was handed the task and does not have it any
	// more, or somebody held it, and the author does not hold it now.
	Declined bool
}

// AuthorFirst reports whether no other session may get the task now. A busy author keeps
// it from nobody: the task goes to a session that is free.
func (b *Back) AuthorFirst() bool {
	return b != nil && !b.Declined && b.State == AuthorFree
}
