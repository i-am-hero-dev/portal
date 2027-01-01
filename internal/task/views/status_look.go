package views

import (
	"strings"
	"time"

	"iamhero.dev/internal/task/model"
)

// claimedLabel is what a task held by an agent reads in a row.
const claimedLabel = "claimed"

// StatusLook is the status in words and the class of its dot, the one
// vocabulary of every task row (Next actions, search results). A task an
// agent currently holds reads "claimed" (cyan, the agent colour of the
// mockup) whatever its workflow status is, except once it is done.
func StatusLook(t *model.Task, now time.Time) (label, dot string) {
	if t.Claim.ActiveAt(now) && t.Status != model.StatusDone {
		return claimedLabel, "t-dot-claim"
	}
	return WorkflowLook(t.Status)
}

// WorkflowLook is a workflow status in words and the class of its dot.
func WorkflowLook(status string) (label, dot string) {
	label = strings.ReplaceAll(status, "_", " ")
	switch status {
	case model.StatusTodo:
		return label, "t-dot-todo"
	case model.StatusInProgress:
		return label, "t-dot-prog"
	case model.StatusDone:
		return label, "t-dot-done"
	case model.StatusHold:
		return label, "t-dot-hold"
	}
	return label, "t-dot-other" // review, cancelled and custom workflow statuses
}

// ShownStatus is the status the task reads as: hold, or its workflow status.
func (t *TaskItem) ShownStatus() string {
	if t.OnHold {
		return model.StatusHold
	}
	return t.Status
}

// workflowWords is the workflow status in words, as the badge writes it.
func (t *TaskItem) workflowWords() string { return strings.ToLower(statusLabel(t.Status)) }
