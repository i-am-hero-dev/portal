package orchestrator

import (
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
)

// ErrAuthorWaits refuses to take a task that a review sent back away from its author.
var ErrAuthorWaits = errx.Conflict("the task came back from a review and waits for the session that wrote the commit")

// ErrSeen refuses to take a task back from a session that knows it has it.
var ErrSeen = errx.Conflict("the session has seen this assignment and may be taking the task now, so it stays there: an assignment moves only before its session has seen it, or when that session is gone")

// Handed is a task that waits for a session which did not claim it yet.
type Handed struct{ TaskKey, SessionID string }

// Moves is what a run may hand to another session now.
type Moves struct {
	Tasks []Handed // each waits for a session that is busy with something else
	Free  []string // the sessions that could take one

	// Nobody has the tasks that can be started, as of Events.Nobody. NobodyRead is false
	// when they could not be read: then nil says nothing.
	Nobody     []Unassigned
	NobodyRead bool
	// Unread: the moves could not be read, so there may be some.
	Unread bool
	// Held says why no new task may start now, "" when one may.
	Held string
}

// Unassigned is a task that can be started and that nobody has.
type Unassigned struct {
	TaskKey, Priority string
	Settle            bool // its text was sent back: the text is settled first
	Step              Step // where the hand-out ranks it
	Reading           model.TextWait
}
