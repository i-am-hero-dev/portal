// Package tierpredict predicts a task's tier from its text, once, when the
// task is created; a task that mixes tiers takes the strictest one.
//
// It is a Temporal workflow because it calls a model and must not slow down
// the task creation that starts it. The model never writes: it returns a
// structured answer, code validates it against the set in force, and only the
// validated tier name reaches the task. It once asked the owner to split a
// mixed task: Settler closes the proposals left from then, and their states
// stay for the calibration's history.
package tierpredict

import (
	"time"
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
	// StateProposed: a split was proposed and the owner's question is open.
	// New runs never get here: a mixed task takes the strictest tier at once,
	// and Settler settles the ones left over.
	StateProposed = "proposed"
	// StateAccepting, StateAccepted and StateRefused are history: how the
	// owner answered a proposal while splits were still offered. Nothing sets
	// them now; the calibration counts them.
	StateAccepting = "accepting"
	StateAccepted  = "accepted"
	StateRefused   = "refused"
	// StateSuperseded: a newer prediction started while this was waiting.
	StateSuperseded = "superseded"
)

// Part is one subtask of a proposed split.
type Part struct {
	// ID is the model's short id of the part ("a").
	ID    string `json:"id" bson:"id"`
	Title string `json:"title" bson:"title"`
	// Tier is a name of the set in force.
	Tier string `json:"tier" bson:"tier"`
	// Covers says which part of the task's work this subtask does.
	Covers string `json:"covers" bson:"covers"`
	// After lists the ids of the parts this one waits for; only in old proposals.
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
	// Tries counts the failed runs in a row before this one (see Sweeper).
	Tries int `bson:"tries,omitempty"`
	// Input is the hash of what the model reads (see inputOf), "" when not
	// known. Final: asking again about the same input makes no sense.
	Input string `bson:"input,omitempty"`
	Final bool   `bson:"final,omitempty"`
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
	// Children maps a part id to the hex id of the subtask created for it, on
	// the runs whose split was accepted.
	Children map[string]string `bson:"children,omitempty"`
}

// Input is what the workflows are started with.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Gen      string `json:"gen"`
	// Trigger says why the run exists (create, edit, predict-again, retry); it is only
	// for the logs.
	Trigger string `json:"trigger,omitempty"`
}

// Names registered on the waiter's main task queue.
const (
	PredictWorkflow = "tierpredict.predict"
	PredictActivity = "tierpredict.run"
	DropActivity    = "tierpredict.drop"
	SettleWorkflow  = "tierpredict.settle"
	SettleActivity  = "tierpredict.settle_proposals"
	SweepName       = "tierpredict.sweep"
	SweepActivity   = "tierpredict.sweep_missing"
)
