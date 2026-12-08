package task

import (
	"fmt"
	"strings"

	"iamhero.dev/pkg/errx"
)

// OpenSubtasksError refuses closing a task to done while some of its
// subtasks are still open (HERO-131). The web asks the person to confirm
// and retries with UpdateInput.CloseWithOpenSubtasks; an agent is told to
// close the subtasks first. It unwraps to a Conflict, so callers that do not
// know it still answer 409 with the message.
type OpenSubtasksError struct {
	Keys []string // open subtask keys, in subtask order
}

func (e *OpenSubtasksError) Error() string {
	shown := e.Keys
	more := ""
	if len(shown) > 5 {
		shown, more = shown[:5], fmt.Sprintf(" and %d more", len(e.Keys)-5)
	}
	return fmt.Sprintf("%d subtask(s) still open: %s%s", len(e.Keys), strings.Join(shown, ", "), more)
}

// Unwrap makes errx see a Conflict.
func (e *OpenSubtasksError) Unwrap() error { return errx.Conflict(e.Error()) }
