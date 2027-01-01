package views

import (
	"fmt"
	"slices"

	"iamhero.dev/internal/task/model"
)

// StatusConfirm is what the status editor asks before it moves the task.
type StatusConfirm struct {
	Status, Reason, Msg, Yes, No string
	// Confirmed says that the soft stops, open subtasks or scenarios, are already accepted.
	Confirmed bool
	// QA are the findings closed over; Shown those of the try before.
	QA, Shown []model.QABlocker
	// AskWhy: the retry is a direct close, so the explanation stays editable.
	AskWhy bool
}

// CloseForm is the state of the "Done…" form.
type CloseForm struct {
	Why, Msg string
	// AskOpen offers the box for open subtasks; Confirmed says it was ticked before.
	AskOpen, Confirmed bool
	QA, Shown          []model.QABlocker
}

func isNewFinding(b model.QABlocker, shown []model.QABlocker) bool {
	return len(shown) > 0 && !model.AllShown([]model.QABlocker{b}, shown)
}

// newFirst puts what was not shown before at the top of the list.
func newFirst(blockers, shown []model.QABlocker) []model.QABlocker {
	rank := func(b model.QABlocker) int {
		if isNewFinding(b, shown) {
			return 0
		}
		return 1
	}
	return slices.SortedStableFunc(slices.Values(blockers), func(a, b model.QABlocker) int { return rank(a) - rank(b) })
}

// CountFindings words the number of findings, for the list and its button.
func CountFindings(n int) string {
	if n == 1 {
		return "1 finding"
	}
	return fmt.Sprintf("%d findings", n)
}

func qaHeading(blockers, shown []model.QABlocker) string {
	added := 0
	for _, b := range blockers {
		if isNewFinding(b, shown) {
			added++
		}
	}
	out := "Closing over " + CountFindings(len(blockers)) + " of QA rounds"
	if added > 0 {
		out += fmt.Sprintf(", %d new", added)
	}
	return out + ":"
}

// blockedByQuestion: an open question refuses the close whatever is confirmed, so nothing is offered.
func blockedByQuestion(t TaskItem, qa []model.QABlocker) bool {
	return len(qa) > 0 && t.BlockingQuestions > 0
}

const answerFirst = "Answer the open question of this task first, then close it over the findings."
