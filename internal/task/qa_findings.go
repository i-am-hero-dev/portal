package task

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// QAFindingsError refuses closing an epic while findings of its QA rounds block it. Only a
// person's QAConfirm over each of them passes it. It unwraps to a Conflict.
type QAFindingsError struct {
	Blockers []model.QABlocker
}

func (e *QAFindingsError) Error() string {
	names := make([]string, len(e.Blockers))
	for i, b := range e.Blockers {
		names[i] = fmt.Sprintf("%s (round %d)", b.Key, b.Round)
	}
	return "epic QA findings keep this task open: " + strings.Join(names, ", ") +
		". Finish or cancel the task of a defect, and wait for the owner's answer about a gap"
}

// Unwrap makes errx see a Conflict.
func (e *QAFindingsError) Unwrap() error { return errx.Conflict(e.Error()) }
