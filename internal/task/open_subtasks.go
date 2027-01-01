package task

import (
	"fmt"
	"strings"

	"iamhero.dev/pkg/errx"
)

// OpenSubtasksError refuses closing a task to done while some of its
// subtasks or pull requests are still open. The web asks the person to confirm
// and retries with UpdateInput.CloseWithOpenSubtasks; an agent is told to
// close the subtasks first. It unwraps to a Conflict, so callers that do not
// know it still answer 409 with the message.
type OpenSubtasksError struct {
	Keys []string // open subtask keys, in subtask order
	// Pulls are the pull requests that are not merged. Only a person is asked about
	// them, an agent cannot close such a task at all.
	Pulls []string
}

func (e *OpenSubtasksError) Error() string {
	var parts []string
	if len(e.Keys) > 0 {
		parts = append(parts, e.subtasks())
	}
	if len(e.Pulls) > 0 {
		word := "pull request "
		if len(e.Pulls) > 1 {
			word = "pull requests "
		}
		parts = append(parts, "not merged yet: "+word+named(e.Pulls))
	}
	return strings.Join(parts, "; ")
}

func (e *OpenSubtasksError) subtasks() string {
	return fmt.Sprintf("%d subtask(s) still open: %s", len(e.Keys), named(e.Keys))
}

// named lists the first five and counts the rest.
func named(names []string) string {
	if len(names) > 5 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:5], ", "), len(names)-5)
	}
	return strings.Join(names, ", ")
}

// Unwrap makes errx see a Conflict.
func (e *OpenSubtasksError) Unwrap() error { return errx.Conflict(e.Error()) }
