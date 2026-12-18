// Package model provides task domain data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// Task represents a unit of work within a project.
// Each task has a unique JIRA-like key (e.g., HERO-1) generated from the
// project's key prefix and a per-project sequential counter.
type Task struct {
	ID          bson.ObjectID `bson:"_id,omitempty"       json:"id"`
	TenantID    string        `bson:"tenantID"            json:"tenantID"`
	ProjectID   bson.ObjectID `bson:"projectID"           json:"projectID"`
	Key         string        `bson:"key"                 json:"key"`
	Number      int64         `bson:"number"              json:"number"`
	Title       string        `bson:"title"               json:"title"`
	Description string        `bson:"description"         json:"description"`
	// Status is the current lifecycle stage. Defaults to StatusTodo on creation;
	// valid values are StatusTodo, StatusInProgress, StatusDone.
	Status string `bson:"status" json:"status"`
	// Type classifies the kind of work. Defaults to TypeChore on creation;
	// valid values are declared as Type* constants in enums.go.
	Type string `bson:"type" json:"type"`
	// Priority indicates urgency. Defaults to PriorityMedium on creation;
	// valid values are declared as Priority* constants in enums.go.
	Priority string `bson:"priority" json:"priority"`
	// ParentTaskID links a subtask to its parent task.
	// Nil means this is a root-level task. Only one level of nesting is allowed.
	ParentTaskID *bson.ObjectID `bson:"parentTaskID,omitempty" json:"parentTaskID,omitempty"`
	// DependencyOrder is the 0-indexed position of this subtask within its parent's subtask list.
	// Used for ordering subtasks; root-level tasks default to 0.
	DependencyOrder int `bson:"dependencyOrder" json:"dependencyOrder"`
	// BlockedBy holds IDs of sibling subtasks that must be completed before this one.
	// Only valid for subtasks — blockers must share the same ParentTaskID.
	BlockedBy []bson.ObjectID `bson:"blockedBy,omitempty" json:"blockedBy,omitempty"`
	// DependsOn holds IDs of tasks (any project of the tenant) that must be
	// done before this task can be moved to done. Validated for cycles.
	DependsOn []bson.ObjectID `bson:"dependsOn,omitempty" json:"dependsOn,omitempty"`
	// StatusHistory records every status transition for audit trail purposes.
	// Embedded in the task document for atomic reads (no join needed).
	StatusHistory []StatusChange `bson:"statusHistory,omitempty" json:"statusHistory,omitempty"`
	// TagHistory logs tag additions, changes and removals (last
	// MaxTagHistory), so the Activity tab shows who tagged what.
	TagHistory []TagChange `bson:"tagHistory,omitempty" json:"tagHistory,omitempty"`
	// References holds external links to Jira, GitHub Issues, Slack threads, etc.
	// Stored as an embedded array — bounded in practice (tens, not hundreds per task).
	References []Reference `bson:"references,omitempty" json:"references,omitempty"`
	// Links are structured pointers to what the task came from and what to
	// read first (transcript, note, PR…); see Link. Replaced as a whole list.
	Links []Link `bson:"links,omitempty" json:"links,omitempty"`
	// LinkHistory logs link additions and removals (last MaxLinkHistory)
	// for the Activity tab.
	LinkHistory []LinkChange `bson:"linkHistory,omitempty" json:"linkHistory,omitempty"`
	// Scenarios are the author's acceptance scenarios (HERO-139); the agent
	// holding the claim cannot change them. ScenarioSeq numbers new ones
	// (S1, S2…, never reused); ScenarioHistory keeps the last changes.
	Scenarios []Scenario `bson:"scenarios,omitempty"       json:"scenarios,omitempty"`
	// RunScope: extra projects an agent run on this task may reach (HERO-286).
	RunScope []RunScopeEntry `bson:"runScope,omitempty" json:"runScope,omitempty"`
	// RunApproval: the owner's yes to the task's template (HERO-286).
	RunApproval *RunApproval `bson:"runApproval,omitempty" json:"runApproval,omitempty"`
	// SecretTaint: made by a run that got run secrets; webhooks send ids only (HERO-290).
	SecretTaint bool `bson:"secretTaint,omitempty" json:"secretTaint,omitempty"`
	ScenarioSeq int  `bson:"scenarioSeq,omitempty"     json:"scenarioSeq,omitempty"`
	// ScenarioRev moves on every scenario write (ScenarioSeq moves only when
	// one is added). A writer stores only if it is still the revision it
	// read, so an edit or removal made meanwhile is never overwritten by a
	// list built before it.
	ScenarioRev int `bson:"scenarioRev,omitempty" json:"scenarioRev,omitempty"`
	// Questions wait for the owner's decision (question.go); QuestionSeq
	// numbers new ones so an id is never reused.
	Questions       []Question       `bson:"questions,omitempty"   json:"questions,omitempty"`
	QuestionSeq     int              `bson:"questionSeq,omitempty" json:"questionSeq,omitempty"`
	ScenarioHistory []ScenarioChange `bson:"scenarioHistory,omitempty" json:"scenarioHistory,omitempty"`
	// LastAnswers copies the latest report's scenario answers (HERO-141),
	// so lists can show the scorecard chip without reading comments.
	LastAnswers []ScenarioResult `bson:"lastAnswers,omitempty" json:"lastAnswers,omitempty"`
	// LastAnswersBy is the name of the agent that sent LastAnswers (HERO-143).
	LastAnswersBy string `bson:"lastAnswersBy,omitempty" json:"lastAnswersBy,omitempty"`
	// Verdicts are the owner's accept / reject per scenario (HERO-142).
	Verdicts []ScenarioVerdict `bson:"verdicts,omitempty" json:"verdicts,omitempty"`
	// VerdictHistory is the append-only archive of verdicts that a newer
	// report cleared (HERO-142), newest last, capped at MaxVerdictHistory.
	// Calibration reads it with Verdicts, so a rejected claim that the agent
	// fixed and re-reported still counts against it (HERO-143).
	VerdictHistory []ScenarioVerdict `bson:"verdictHistory,omitempty" json:"verdictHistory,omitempty"`
	// ProdChecks are the machine checks of @prod scenarios that iamhero ran
	// itself (HERO-145); only the waiter writes them.
	ProdChecks []ProdCheck `bson:"prodChecks,omitempty" json:"prodChecks,omitempty"`
	// CIChecks are the GitHub check runs of @ci scenarios (HERO-144); only
	// the webhook path writes them.
	CIChecks []CICheck `bson:"ciChecks,omitempty" json:"ciChecks,omitempty"`
	// PendingLinkLog carries the entries of the current edit from the service
	// to storage.Update, which pushes them to LinkHistory in the same update
	// (atomic with the new Links). Never persisted as a field itself.
	PendingLinkLog []LinkChange `bson:"-" json:"-"`
	// PendingTier is the pending actual tier of a hand-over, prepared by the
	// review hook; storage.Update stores it in the same update as the status
	// (atomic with the move to review) and clears it. Never persisted itself.
	PendingTier *tasktier.Staged `bson:"-" json:"-"`
	// Source says where the task came from (meeting, chat, mail…); nil =
	// unknown. Changes are logged in LinkHistory (Source entries).
	Source *Source `bson:"source,omitempty" json:"source,omitempty"`
	// DeferUntil hides the task from "available" views until this moment
	// (OmniFocus "defer date"). Nil = available now.
	DeferUntil *time.Time `bson:"deferUntil,omitempty" json:"deferUntil,omitempty"`
	// DueAt is the deadline. Drives the due-soon/overdue views.
	DueAt *time.Time `bson:"dueAt,omitempty" json:"dueAt,omitempty"`
	// Flagged marks the task as important right now (OmniFocus flag).
	Flagged bool `bson:"flagged,omitempty" json:"flagged,omitempty"`
	// CompletedAt is set when the task enters "done" and cleared when it
	// leaves it; used by repeating tasks and the review view.
	CompletedAt *time.Time `bson:"completedAt,omitempty" json:"completedAt,omitempty"`
	// CancelReason says why the task was cancelled; set together with
	// StatusCancelled and cleared when the task is reactivated.
	CancelReason string `bson:"cancelReason,omitempty" json:"cancelReason,omitempty"`
	// Tier holds the task tier values (predicted, actual, owner's) and their
	// history. Written only through the tier service, never by the general
	// Update, so a task edit cannot overwrite it. Nil = nothing recorded.
	Tier *tasktier.Values `bson:"tier,omitempty" json:"tier,omitempty"`
	// PRDReview is the check of an agent-made task against the project PRD
	// (see PRDReview). Set when the task is created; nil = no review applies.
	PRDReview *PRDReview `bson:"prdReview,omitempty" json:"prdReview,omitempty"`
	// Claim is the current agent lease; changed only via Claim/Release.
	Claim *Claim `bson:"claim,omitempty" json:"claim,omitempty"`
	// ClaimLog lists the last MaxClaimLog claims and releases (who, when),
	// written only by AppendClaimEvent, never by the general Update.
	ClaimLog []ClaimEvent `bson:"claimLog,omitempty" json:"claimLog,omitempty"`
	// Repeat makes the task recur on completion; nil = one-off.
	Repeat *RepeatState `bson:"repeat,omitempty" json:"repeat,omitempty"`
	// Tags are GTD contexts and labels ("home", "client:acme"). Keys are
	// unique per task; see TagPair. Changed only via SetTag/RemoveTag.
	Tags []TagPair `bson:"tags,omitempty" json:"tags,omitempty"`
	// AssigneeID is the user ID of the person responsible for this task.
	// Nil means the task is unassigned.
	AssigneeID *string `bson:"assigneeID,omitempty" json:"assigneeID,omitempty"`
	// LastStatusChangeAt is denormalized from the last StatusHistory entry's
	// ChangedAt. Enables index-backed stale detection queries without $expr.
	// Updated atomically whenever StatusHistory is appended.
	LastStatusChangeAt *time.Time `bson:"lastStatusChangeAt,omitempty" json:"lastStatusChangeAt,omitempty"`
	// StaleAt is set by the stale detection agent when this task has been
	// in the same status longer than the configured threshold. Cleared
	// automatically when the task status changes or a comment is added.
	// Managed ONLY by MarkStale/ClearStale — excluded from general Update $set.
	StaleAt *time.Time `bson:"staleAt,omitempty" json:"staleAt,omitempty"`
	// DaysSinceLastChange is computed during stale detection. Shows how many
	// days the task has been in the current status. Managed ONLY by MarkStale/ClearStale.
	DaysSinceLastChange int        `bson:"daysSinceLastChange,omitempty" json:"daysSinceLastChange,omitempty"`
	CreatedAt           time.Time  `bson:"createdAt"                    json:"createdAt"`
	UpdatedAt           time.Time  `bson:"updatedAt"                    json:"updatedAt"`
	DeletedAt           *time.Time `bson:"deletedAt,omitempty"          json:"deletedAt,omitempty"`
}

// IsStale reports whether this task has been flagged as stale by the
// stale detection agent. A stale task has been in the same status
// longer than the configured threshold.
func (t *Task) IsStale() bool { return t.StaleAt != nil }
