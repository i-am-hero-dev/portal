// Package questiontriage sorts the questions agents ask the owner before they
// reach the inbox. A small model decides, per question, whether the agent can
// settle it itself or repeats a question that is already open; both go back to
// the agent with the reason. Everything else, and every failure on the way,
// goes to the owner.
package questiontriage

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
)

// Names of the workflows and activities.
const (
	WorkflowName      = "QuestionTriage"
	SweepWorkflowName = "QuestionTriageSweep"
	DecideActivity    = "QuestionTriageDecide"
	SettleActivity    = "QuestionTriageSettle"
	TellActivity      = "QuestionTriageTell"
	SweepActivity     = "QuestionTriageSweepRun"
)

// Model sorts the questions: the smallest Claude model, by the owner's choice.
const Model = "claude-haiku-5-5"

// Input is the questions of one ask_owner call.
type Input struct {
	TenantID    string
	TaskID      string
	QuestionIDs []string
}

// One is a single question of an Input.
type One struct {
	TenantID   string
	TaskID     string
	QuestionID string
}

// Tasks is the task service as the triage needs it.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	ListOpenQuestions(ctx context.Context) ([]*taskmodel.Task, error)
	SettleTriage(ctx context.Context, taskID, qid string, to *taskmodel.QuestionTriage) (*taskmodel.Question, error)
	TellReturned(ctx context.Context, taskID, qid string) error
}

// Rules returns the project's own rules on questions, "" when it has none.
type Rules interface {
	ProjectRules(ctx context.Context, tenantID string, projectID bson.ObjectID) (string, error)
}

// Budget is the money the triage may spend in one UTC day, in millionths of a
// US dollar. Reserve takes an amount before a call and answers false when the
// day has no room for it; Return gives back what the call did not use.
type Budget interface {
	Reserve(ctx context.Context, day time.Time, micros int64) (bool, error)
	Return(ctx context.Context, day time.Time, micros int64) error
}

// StaleStore finds questions whose triage never ended.
type StaleStore interface {
	StaleTriages(ctx context.Context, before time.Time) ([]taskstore.StaleTriage, error)
}

// Triager holds what the activities need. Rules may be nil (no GitHub App).
// LLM must send one request per Complete: a reservation covers one.
type Triager struct {
	Tasks  Tasks
	Rules  Rules
	Budget Budget
	LLM    llm.Client
	Log    *zap.Logger
}
