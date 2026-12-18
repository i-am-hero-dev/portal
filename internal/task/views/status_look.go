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
	label = strings.ReplaceAll(t.Status, "_", " ")
	switch t.Status {
	case model.StatusTodo:
		return label, "t-dot-todo"
	case model.StatusInProgress:
		return label, "t-dot-prog"
	case model.StatusDone:
		return label, "t-dot-done"
	}
	return label, "t-dot-other" // review, cancelled and custom workflow statuses
}
