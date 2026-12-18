// Package tierpredict predicts a task's tier from its text, once, when the
// task is created, and when no single tier fits it proposes subtasks.
//
// It is a Temporal workflow because it calls a model and must not slow down
// the task creation that starts it. The model never writes: it returns a
// structured answer, code validates it against the set in force, and only the
// validated tier name reaches the task. A split is only a question for the
// owner; the subtasks are created when the owner accepts it, once.
package tierpredict

import (
	"time"

	taskmodel "iamhero.dev/internal/task/model"
)

// States of a Run.
const (
	// StateRunning: the prediction was started and has not finished.
	StateRunning = "running"
	// StateApplying: the model's validated answer is stored on the run and is
	// being written to the task; a retry finishes from the stored answer
	// instead of asking the model again.
	StateApplying = "applying"
	// StateApplied: a tier name was recorded as the task's predicted tier.
	StateApplied = "applied"
	// StateDiscarded: the answer came too late (the owner set a tier, or a
	// newer prediction started) and was not applied.
	StateDiscarded = "discarded"
	// StateSkipped: the rules said not to ask the model (see Skip).
	StateSkipped = "skipped"
	// StateDropped: the model's answer stayed invalid after the retries, or
	// the model could not be used; nothing was recorded.
	StateDropped = "dropped"
	// StateProposed: a split is proposed; the owner's question is open.
	StateProposed = "proposed"
	// StateAccepting: the owner accepted; the subtasks are being created.
	StateAccepting = "accepting"
	// StateAccepted: the subtasks exist.
	StateAccepted = "accepted"
	// StateRefused: the owner answered otherwise; nothing was created.
	StateRefused = "refused"
	// StateSuperseded: a newer prediction started while this was waiting.
	StateSuperseded = "superseded"
)

// Part is one subtask of a proposed split.
type Part struct {
	// ID is the model's short id of the part ("a"); After refers to it.
	ID    string `json:"id" bson:"id"`
	Title string `json:"title" bson:"title"`
	// Tier is a name of the set in force.
	Tier string `json:"tier" bson:"tier"`
	// Covers says which part of the task's work this subtask does.
	Covers string `json:"covers" bson:"covers"`
	// After lists the ids of the parts this one waits for.
	After []string `json:"after,omitempty" bson:"after,omitempty"`
}

// Run is one prediction of one task, stored in "tier_predictions". A task has
// several over its life (creation, the owner's re-predict); the newest one is
// the only one that may still change the task.
type Run struct {
	TenantID string `bson:"tenantID"`
	TaskID   string `bson:"taskID"`
	// Gen names the run; it is the workflow's and the question's reference.
	Gen       string    `bson:"gen"`
	StartedAt time.Time `bson:"startedAt"`
	// FinishedAt is when it left the running state.
	FinishedAt time.Time `bson:"finishedAt,omitempty"`
	State      string    `bson:"state"`
	// Note says why a run was skipped or dropped, in words for the task page.
	Note string `bson:"note,omitempty"`
	// Tier and Reason are the validated answer for StateApplied.
	Tier   string `bson:"tier,omitempty"`
	Reason string `bson:"reason,omitempty"`
	// Model and the token counts are the call's cost.
	Model     string `bson:"model,omitempty"`
	InTokens  int64  `bson:"inTokens,omitempty"`
	OutTokens int64  `bson:"outTokens,omitempty"`
	// Parts is the proposed split; QuestionID the owner's question about it.
	Parts      []Part `bson:"parts,omitempty"`
	QuestionID string `bson:"questionID,omitempty"`
	// Children maps a part id to the key hex id of the subtask created for it:
	// the record that makes accepting safe to run twice.
	Children map[string]string `bson:"children,omitempty"`
}

// Input is what the workflows are started with.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Gen      string `json:"gen"`
}

// Names registered on the waiter's main task queue.
const (
	PredictWorkflow = "tierpredict.predict"
	PredictActivity = "tierpredict.run"
	DropActivity    = "tierpredict.drop"
	AcceptWorkflow  = "tierpredict.accept"
	AcceptActivity  = "tierpredict.create_subtasks"
)

// RefPrefix starts the Ref of a split question; the rest is the run's Gen.
const RefPrefix = taskmodel.SplitRefPrefix
