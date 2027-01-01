package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// QuestionInput is one new question: the text, why it matters and the
// asker's recommended answer (both optional here, but a recommendation is what
// lets the owner answer in one click). From agents ask_owner requires Why,
// Recommended and Tried.
//
// One question is one decision with a short answer. A proposal with several
// parts (a split, a list of changes) is asked as several questions, one per
// part, never as a list packed into Recommended: the owner answers on a phone
// and must be able to read and accept the parts one by one. When one answer
// is clearly safe, the asker decides instead of asking. Rules for askers:
// internal/task/CLAUDE.md.
type QuestionInput struct {
	Text        string
	Why         string
	Recommended string
	// Tried is what the asker checked before asking.
	Tried string
	// Answer, when set, is what the owner already answered in the chat:
	// the question is stored answered (model.AnswerChat), not open.
	Answer string
	// Commits are the full shas the recommended answer approves for release.
	Commits []string
	// Publish is the version of a library that a yes publishes.
	Publish *model.Publish
	// MergePR is the pull request it asks to merge.
	MergePR *model.PullRef
	// Positions are what two models said about it. With Answer it is their
	// common decision (model.AnswerAgreed), not the owner's.
	Positions []model.Position
	// OwnerHands is what the work needs from somebody with the say, Kind who that is.
	OwnerHands, Kind string
	// RecordedBy says who gave the Answer when it was not the asker (model.ByOrchestrator).
	RecordedBy string
	// SessionID is the asking session; empty if unknown (see model.Question).
	SessionID string
	// Replaces is the answered question whose decision this one changes.
	Replaces string
	// Ref is set by code only (see model.Question.Ref).
	Ref string
}

// MergedPull is a merged pull request of a task and the commit it became.
type MergedPull struct {
	model.PullRef
	SHA string
}

// QuestionAnswer is one answer of AnswerQuestions: the question id and
// either Accept (take the recommendation, Answer is ignored) or Answer.
type QuestionAnswer struct {
	QuestionID string
	Answer     string
	Accept     bool
}

// QuestionSettled is one answer of SettleQuestions to an open question.
type QuestionSettled struct {
	QuestionID string
	Answer     string
	// Kind is needed when the question asks for something of the owner and does not
	// say of which kind (see model.Question.MaySettle).
	Kind string
	// Positions are the two comments that agree. Without them Answer is what the
	// owner said in a chat.
	Positions []model.Position
}

// QuestionTriage starts the sorting of an agent's new questions. It returns
// once the sorting is started, not when it is done.
type QuestionTriage interface {
	StartTriage(ctx context.Context, taskID string, questionIDs []string) error
}

// Publisher publishes a version of a library on the owner's yes.
type Publisher interface {
	// CheckPublish says why p cannot be asked for on this task; nil = it can.
	CheckPublish(ctx context.Context, t *model.Task, p *model.Publish) error
	// StartPublish returns once the work is started. It is called just before the
	// answer is stored, and does nothing when that fails.
	StartPublish(ctx context.Context, taskID, questionID string) error
}

// MergeQuestions ends the questions that ask for a merge when nobody has to answer them.
type MergeQuestions interface {
	EndMergeQuestions(ctx context.Context, id bson.ObjectID, merged []MergedPull) error
	// WithdrawMergeQuestions ends the named ones because their pull request is not ready.
	WithdrawMergeQuestions(ctx context.Context, id bson.ObjectID, questions []string, why string) error
}

// QuestionDesk asks the owner questions on a task and records the answers.
// Agents and the owner may ask; only the owner (a user actor) answers, but for what
// SettleQuestions records.
type QuestionDesk interface {
	AskQuestions(ctx context.Context, taskID string, items []QuestionInput) (*model.Task, []model.Question, error)
	// AnswerQuestion answers one open question: with the recommendation
	// when accept is true (answer is ignored), else with answer.
	AnswerQuestion(ctx context.Context, taskID, questionID, answer string, accept bool) (*model.Task, *model.Question, error)
	// AnswerQuestions answers several open questions of one task and tells
	// the agents once per asking session (one message listing the answers).
	AnswerQuestions(ctx context.Context, taskID string, answers []QuestionAnswer) (*model.Task, []model.Question, error)
	// SettleQuestions records, for an agent, answers to open questions: what two
	// models agreed on, or what the owner said in a chat. What only the owner gives is
	// refused.
	SettleQuestions(ctx context.Context, taskID string, answers []QuestionSettled) (*model.Task, error)
	// CloseUnneeded closes, for an agent, open access questions that two models found no
	// longer needed; Answer is their reason. Nothing follows from it but that the task no
	// longer waits for them.
	CloseUnneeded(ctx context.Context, taskID string, ends []QuestionSettled) (*model.Task, error)
	// AskAgain makes a new open question from one that CloseUnneeded closed. Only the
	// owner may, and once per question.
	AskAgain(ctx context.Context, taskID, questionID string) (*model.Task, error)
	// ListOpenQuestions returns the tasks with open questions.
	ListOpenQuestions(ctx context.Context) ([]*model.Task, error)
	// CountOpenQuestions counts open questions over all tasks.
	CountOpenQuestions(ctx context.Context) (int, error)
}

// AskedAgainStore is the storage side of QuestionDesk.AskAgain: q is appended only while
// the task is as AskAgain checked it; false when it is not.
type AskedAgainStore interface {
	AddAskedAgain(ctx context.Context, taskID bson.ObjectID, prevSeq int, q *model.Question) (bool, error)
}

// UnneededCloser is the storage side of QuestionDesk.CloseUnneeded: one question, closed
// only while it waits for the owner and its task is not cancelled, else a conflict.
type UnneededCloser interface {
	CloseUnneeded(ctx context.Context, taskID bson.ObjectID, qid string, a *model.SettledAnswer, at time.Time) error
}

// FilteredQuestions shows the owner the questions the sorting sent back to the
// agents, so that a wrong decision of it does not stay unseen. The task service
// implements it; callers type-assert it.
type FilteredQuestions interface {
	// ListReturnedQuestions returns the unfinished tasks with a returned question.
	ListReturnedQuestions(ctx context.Context) ([]*model.Task, error)
	// TakeQuestion puts a returned question into the owner's own list, where it
	// is open like any other. Only the owner may.
	TakeQuestion(ctx context.Context, taskID, questionID string) error
}

// SlimWorkingSet is implemented by the task service: the working set with
// only the fields the GTD views read, for counting. Callers
// type-assert it and fall back to Service.WorkingSet.
type SlimWorkingSet interface {
	WorkingSetSlim(ctx context.Context, doneSince time.Time) ([]*model.Task, error)
}

// ListWorkingSet is implemented by the task service: the working set without
// the long texts and histories, to show tasks as rows. Callers type-assert it
// and fall back to Service.WorkingSet.
type ListWorkingSet interface {
	WorkingSetForLists(ctx context.Context, doneSince time.Time, need model.ListNeeds) ([]*model.Task, error)
}

// SubtaskRows is implemented by the task service: the subtasks of a parent as
// ListSubtasks gives them, without the long texts and histories, to show them as
// rows. Callers type-assert it and fall back to Service.ListSubtasks.
type SubtaskRows interface {
	SubtaskRows(ctx context.Context, parentID string) ([]*model.Task, error)
}

// VisibleIDs is implemented by the task service: which of the ids are live
// tasks the session may see, in one query.
type VisibleIDs interface {
	VisibleIDs(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]bool, error)
}
