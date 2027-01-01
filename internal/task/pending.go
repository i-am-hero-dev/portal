package task

import (
	"fmt"
	"time"

	"iamhero.dev/internal/task/model"
)

// PendingMessage is ErrMessagePending with who was given the task, how that ended and until
// when the message can arrive.
func PendingMessage(end *model.AssignmentEnd, until time.Time) error {
	how := "ran out"
	if end.How == model.EndRefused {
		how = "was refused"
	}
	return ErrMessagePending.Wrap(fmt.Errorf("the assignment to session %s %q %s, and its message can arrive until %s",
		end.SessionID, end.SessionName, how, until.UTC().Format(time.RFC3339)))
}
