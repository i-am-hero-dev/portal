package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// QuestionInput is one new question: the text, why it matters and the
// asker's recommended answer (both optional, but a recommendation is what
// lets the owner answer in one click).
type QuestionInput struct {
	Text        string
	Why         string
	Recommended string
	// Answer, when set, is what the owner already answered in the chat:
	// the question is stored answered (model.AnswerChat), not open.
	Answer string
	// SessionID is the asking session; empty if unknown (see model.Question).
	SessionID string
	// Ref is set by code only (see model.Question.Ref).
	Ref string
}

// QuestionAnswer is one answer of AnswerQuestions: the question id and
// either Accept (take the recommendation, Answer is ignored) or Answer.
type QuestionAnswer struct {
	QuestionID string
	Answer     string
	Accept     bool
}

// QuestionDesk asks the owner questions on a task and records the answers.
// Agents and the owner may ask; only the owner (a user actor) answers.
type QuestionDesk interface {
	AskQuestions(ctx context.Context, taskID string, items []QuestionInput) (*model.Task, []model.Question, error)
	// AnswerQuestion answers one open question: with the recommendation
	// when accept is true (answer is ignored), else with answer.
	AnswerQuestion(ctx context.Context, taskID, questionID, answer string, accept bool) (*model.Task, *model.Question, error)
	// AnswerQuestions answers several open questions of one task and tells
	// the agents once per asking session (one message listing the answers).
	AnswerQuestions(ctx context.Context, taskID string, answers []QuestionAnswer) (*model.Task, []model.Question, error)
	// ListOpenQuestions returns the tasks with open questions.
	ListOpenQuestions(ctx context.Context) ([]*model.Task, error)
	// CountOpenQuestions counts open questions over all tasks.
	CountOpenQuestions(ctx context.Context) (int, error)
}
