package views

import (
	"fmt"

	"iamhero.dev/internal/task/model"
)

// QuestionsData feeds the Questions block of the task page: open questions
// first (each with its accept / answer forms), answered ones after.
type QuestionsData struct {
	TaskID   string
	Open     []model.Question
	Answered []model.Question
	// Moot are the questions the system closed because they no longer apply:
	// shown dim under the decisions, never counted as one.
	Moot []model.Question
}

// NewQuestionsData splits a task's questions into open and answered, each
// in the order asked.
func NewQuestionsData(t *model.Task) QuestionsData {
	d := QuestionsData{TaskID: t.ID.Hex()}
	for i := range t.Questions {
		switch q := t.Questions[i]; {
		case q.Open():
			d.Open = append(d.Open, q)
		case q.AnsweredWith == model.AnswerMoot:
			d.Moot = append(d.Moot, q)
		default:
			d.Answered = append(d.Answered, q)
		}
	}
	return d
}

// Empty: the task has no questions; the block renders as an empty anchor
// that still refreshes when an agent asks one.
func (d *QuestionsData) Empty() bool { return len(d.Open)+len(d.Answered)+len(d.Moot) == 0 }

// countLine is the count next to the Questions header (answered ones are
// counted in the Decisions header).
func (d *QuestionsData) countLine() string { return fmt.Sprintf("%d open", len(d.Open)) }

// questionsSkip holds the push while the owner types an answer.
var questionsSkip = skipWhile("task-changed", "busy", "#task-questions")

func questionsTriggers(taskID string) string {
	return "fresh-refresh, task-changed-" + taskID + " from:body, " + offlinePoll
}

func answerURL(taskID, qid string) string {
	return "/tasks/" + taskID + "/questions/" + qid + "/answer"
}

// decisionMeta is the small line under a decision: who answered, how, who
// asked or recorded it, and when.
func decisionMeta(q *model.Question) string {
	var who string
	switch q.AnsweredWith {
	case model.AnswerRecommended:
		who = "owner accepted the recommendation · asked by " + q.AskedBy
	case model.AnswerMoot:
		return "closed by the system, no longer needed"
	case model.AnswerChat:
		who = "owner, in chat · recorded by " + q.AskedBy
	default:
		who = "owner answered · asked by " + q.AskedBy
	}
	if q.AnsweredAt == nil {
		return who
	}
	return who + " · " + q.AnsweredAt.UTC().Format("2006-01-02 15:04") + " UTC"
}

func ownPlaceholder(q *model.Question) string {
	if q.Recommended != "" {
		return "or write your own answer"
	}
	return "your answer"
}

// qDomID is an element id of one question; the task id keeps it unique on
// any page that could show several tasks.
func qDomID(prefix, taskID, qid string) string { return prefix + "-" + taskID + "-" + qid }

// questionsChip is the header chip that opens the right column below 1280px.
func questionsChip(n int) string {
	if n == 1 {
		return "1 QUESTION"
	}
	return fmt.Sprintf("%d QUESTIONS", n)
}
