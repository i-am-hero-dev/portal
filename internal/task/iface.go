// Package task provides task management domain types and interfaces.
// Tasks represent units of work within a project, identified by JIRA-like keys
// (e.g., HERO-1, HERO-2) using per-project sequential counters.
package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// MaxTaskDepth is how deep tasks nest: a root task is level 1, so 4 allows
// three levels of subtasks (action groups inside action groups).
const MaxTaskDepth = 4

// Domain errors.
var (
	ErrTaskNotFound = errx.NotFound("task not found")
	// ErrTaskChanged: somebody wrote the task after it was read for this update.
	ErrTaskChanged        = errx.Conflict("the task changed while it was being saved; your change is not in it, try again")
	ErrTaskTitleRequired  = errx.Validation("task title is required")
	ErrDeferReasonTooLong = errx.Validation("the defer reason must be 200 characters or less").On("deferReason")
	ErrDeferReasonNoDate  = errx.Validation("a defer reason needs a defer date: set the date until which the task waits").On("deferReason")
	// ErrDeferAfterDue comes with both dates (Wrap) and names the form field.
	ErrDeferAfterDue     = errx.Validation("the defer date is after the due date, so the task would be hidden until after it is due").On("deferUntil")
	ErrTaskTitleTooLong  = errx.Validation("task title must be 200 characters or less")
	ErrInvalidTaskType   = errx.Validation("invalid task type: must be one of feature, bug, refactor, chore, research, docs")
	ErrInvalidPriority   = errx.Validation("invalid priority: must be one of low, medium, high, critical")
	ErrInvalidStatus     = errx.Validation("invalid status: not in project workflow")
	ErrCancelReason      = errx.Validation("a reason is required to cancel a task (max 500 characters)")
	ErrAlreadyCancelled  = errx.Validation("task is already cancelled")
	ErrInvalidTransition = errx.Validation("invalid status transition")
	// Someday/maybe (HERO-147).
	// ErrAwaitingReview: an agent-made task is claimable only after the review
	// against the project PRD ends (or its deadline passes).
	ErrAwaitingReview      = errx.Conflict("this task is awaiting review against the project PRD: it can be claimed once the verdict is in")
	ErrSomedayClaim        = errx.Validation("a someday task cannot be claimed: move it to todo first (that is the decision to do it)")
	ErrSomedayClosed       = errx.Validation("a done or cancelled task cannot go to someday: reopen it first")
	ErrSomedayHeld         = errx.Conflict("task is claimed: release it before moving it to someday")
	ErrSomedayReason       = errx.Validation("a reason is required to park started work in someday (max 500 characters)")
	ErrAlreadySomeday      = errx.Validation("task is already in someday")
	ErrSubtaskNesting      = errx.Validation("subtasks can be nested at most 4 levels deep")
	ErrParentNotFound      = errx.NotFound("parent task not found")
	ErrCircularDependency  = errx.Validation("circular dependency detected")
	ErrCommentNotFound     = errx.NotFound("comment not found")
	ErrCommentExists       = errx.Conflict("a comment with this id exists")
	ErrCommentBodyRequired = errx.Validation("comment body is required")
	ErrCommentBodyTooLong  = errx.Validation("comment body must be 10000 characters or less")
	ErrTaskClaimed         = errx.Conflict("task is claimed by another agent")
	ErrClaimNotHeld        = errx.Conflict("you do not hold the claim on this task")
	ErrInvalidCommentType  = errx.Validation("invalid comment type: must be one of note, progress, blocker, review, decision, design, system, command")
)

// CreateInput holds the data needed to create a task.
type CreateInput struct {
	// SecretTaint: made by a run that got run secrets: webhooks send ids only. SecFinding: see model.Task.
	SecretTaint bool
	Code        ByCode // what only code sets, see ByCode
	// OwnerAsked is an agent's short quote of the owner's request for this
	// task. It skips the PRD review (when that is on) and is shown to the
	// owner. Ignored for tasks the owner or the system creates.
	OwnerAsked   string
	ProjectID    string
	ParentTaskID string // optional — empty means root task
	Title        string
	Description  string
	Type         string // defaults to "chore" if empty
	Priority     string // defaults to "medium" if empty
	AssigneeID   string // empty = unassigned
	DeferUntil   string // optional, same formats as UpdateInput.DeferUntil
	DeferReason  string // optional, only with DeferUntil: what the task waits for
	DueAt        string // optional
	// DatesCopied: the dates come from an existing task (the next occurrence of
	// a repeating one), so defer after due is kept instead of refused.
	DatesCopied bool
	Flagged     bool
	Links       []model.Link  // optional, validated by model.NormalizeLinks
	Source      *model.Source // optional: where the task came from, validated by model.NormalizeSource
	SecFinding  *bson.ObjectID
}

// UpdateInput holds the data for updating a task.
// Pointer fields indicate optional updates — nil means "don't change".
type UpdateInput struct {
	// From is the task the caller compared its input with: the update fails with ErrTaskChanged
	// when it was written since. Without it the input is applied again to the newer task.
	From            *model.Task
	FiledPoints     []string // only code sets it: added to those of the task, see model.Task
	Title           *string
	Description     *string
	Status          *string
	Type            *string
	Priority        *string
	AssigneeID      *string  // pointer to distinguish "unset" from "set to empty"
	DependencyOrder *int     // for reordering subtasks
	BlockedBy       []string // hex string ObjectIDs of blocking siblings
	// DeferUntil / DueAt: nil = unchanged, "" = clear, otherwise a date
	// "2006-01-02" (start of day UTC) or an RFC3339 timestamp.
	DeferUntil *string
	// DeferReason: nil = unchanged, "" = clear. It goes away with the date.
	DeferReason *string
	DueAt       *string
	Flagged     *bool
	// Checkoff sets Status directly, ignoring the project's transition rules
	// (the status must still exist in the workflow). Used by the GTD
	// "complete"/"reopen" checkbox; dependencies are still enforced.
	Checkoff bool
	// CloseWithOpenSubtasks confirms a move to done while subtasks are open
	// (HERO-131); without it such a move fails with *OpenSubtasksError.
	CloseWithOpenSubtasks bool
	// QAConfirm are the QA findings a person was shown and closes an epic over. Only a page
	// sets it; it counts for a user alone, and only while nothing else blocks.
	QAConfirm []model.QABlocker
	// HandOverUnreported confirms a move to review while scenarios are not
	// answered by the latest report (HERO-142).
	HandOverUnreported bool
	// HandOverChecked: report_progress or the runner moves it and saw to its pull request.
	// NoCommits: the runner's run made none. See HandOverGate.
	HandOverChecked, NoCommits bool
	// FromPage: the answer draws a page or a part of one, so it waits for nothing outside.
	FromPage bool
	// RestoresReview: the move to review undoes the one a back made, so it is no
	// hand-over: no review and no check starts. See ReviewRestorer.
	RestoresReview bool
	// FromWorkStatus: the workflow is asked for the step from the status the work left the
	// task in (model.Task.WorkMove), not from the todo of a task nobody holds.
	FromWorkStatus bool
	// ByPath: one write may take the place of several steps, when the workflow has a way there.
	ByPath bool
	// SentBackAt: the move is what a back on this commit does, see model.StatusChange.SentBackAt.
	SentBackAt   string
	MovedFor     string // see model.StatusChange.MovedFor
	ConflictBack bool   // see model.StatusChange.ConflictBack
	// WhileClaimed: the write holds only while this claim is live.
	WhileClaimed *model.Claim
	// LeaveParent keeps the parent open when this closes its last open
	// subtask: the caller may close only what it has checked.
	LeaveParent bool
	// CloseDirect closes the task to done from any status in one call
	// (HERO-249): the owner only, from the web UI. Reason is then required
	// (min 10 chars, a real sentence). The service walks the workflow path to
	// done as Auto transitions. Agent actors are refused, and the REST/MCP
	// handlers never set this field, so agents keep the normal workflow.
	CloseDirect bool
	// Auto marks the status change as a system step of a direct close; it is
	// set by the service itself for each step, never by a caller.
	Auto bool
	// Reason is required when Status is "cancelled" (why the task was
	// dropped); optional when Status is "done" (why it was closed, e.g.
	// straight from todo), kept in the status history; ignored otherwise.
	Reason *string
	// Repeat sets the repeat rule; ClearRepeat removes it.
	Repeat      *model.RepeatRule
	ClearRepeat bool
	// DependsOn replaces the task's dependencies: nil = don't change,
	// empty = clear, otherwise hex ObjectIDs of tasks that must be done first.
	DependsOn []string
	// ParentTaskID moves the task: nil = unchanged, "" = detach to the top
	// level, otherwise the hex ID of the new parent (same project, no cycle,
	// nesting within MaxTaskDepth). Its subtasks move with it.
	ParentTaskID *string
	// Links replaces the whole link list: nil = don't change, empty = clear.
	Links *[]model.Link
	// Source replaces the task's source as a whole: nil = don't change, a
	// value = set (validated by model.NormalizeSource; fields not sent are
	// dropped, send the whole object). ClearSource removes it; the two
	// together are a validation error. An explicit flag is used instead of
	// "empty object clears" so a half-filled form can never wipe a source.
	Source      *model.Source
	ClearSource bool
	// Hold puts the task on hold; LiftHold lifts every reason that stands and
	// says why the task no longer waits. The workflow status stays.
	Hold     *HoldInput
	LiftHold *string
}

// Service defines the task business logic.
type Service interface {
	Create(ctx context.Context, input *CreateInput) (*model.Task, error)
	GetByID(ctx context.Context, id string) (*model.Task, error)
	GetByKey(ctx context.Context, key string) (*model.Task, error)
	List(ctx context.Context, projectID string) ([]*model.Task, error)
	// ListSubtasks returns subtasks of a parent task sorted by dependency order.
	ListSubtasks(ctx context.Context, parentID string) ([]*model.Task, error)
	Update(ctx context.Context, id string, input *UpdateInput) (*model.Task, error)
	// ReorderSubtask moves a subtask to a new position within its parent's subtask list.
	ReorderSubtask(ctx context.Context, taskID string, newOrder int) error
	Delete(ctx context.Context, id string) error
	// AddReference validates the URL, auto-detects source type, checks for duplicate
	// URLs on this task, and persists the reference. Returns the created Reference.
	AddReference(ctx context.Context, taskID, url, label string) (*model.Reference, error)
	// RemoveReference removes a reference by URL from the task.
	RemoveReference(ctx context.Context, taskID, url string) error
	// WorkingSet returns open tasks plus tasks completed since doneSince.
	WorkingSet(ctx context.Context, doneSince time.Time) ([]*model.Task, error)
	// SubtaskCounts returns done/total direct subtasks per parent hex ID;
	// parents without subtasks are absent. Invalid IDs are skipped.
	SubtaskCounts(ctx context.Context, parentIDs []string) (map[string]model.SubtaskCount, error)
	// ProjectStepCounts returns done/total top-level tasks per project hex ID.
	ProjectStepCounts(ctx context.Context, projectIDs []string) (map[string]model.SubtaskCount, error)
	// DescriptionHistory lists edits of the task description, newest first.
	DescriptionHistory(ctx context.Context, taskID string) ([]*model.DescriptionChange, error)
	// SetTag adds the key:value tag; a key may hold several values
	// (person:a, person:b). Adding a tag the task has is a no-op.
	SetTag(ctx context.Context, taskID, key, value string) (*model.Task, error)
	// RemoveTag removes "key:value" (one value) or "key" (all its values).
	RemoveTag(ctx context.Context, taskID, key string) (*model.Task, error)
	// Claim leases the task to the context actor for ttl (renewing its own
	// claim); fails with Conflict while another actor's claim is active.
	Claim(ctx context.Context, taskID string, ttl time.Duration) (*model.Task, error)
	// ClaimWaiting is Claim by a holder that only waits for something, such as a CI run,
	// so the task leaves it room for another one. "" is Claim: the work goes on.
	ClaimWaiting(ctx context.Context, taskID string, ttl time.Duration, waitsFor string) (*model.Task, error)
	// Release drops the context actor's claim; a user may release any claim.
	Release(ctx context.Context, taskID string) (*model.Task, error)
	// ReleaseHeldBy drops the task's claim only if it is active and held by
	// the given actor id right now, atomically against the claim that was
	// read (ErrClaimNotHeld otherwise). For an owner acting on a session row
	// that may be stale.
	ReleaseHeldBy(ctx context.Context, taskID, holderID string) (*model.Task, error)
	// RenewClaimFromSession extends the task's active claim on behalf of a
	// hooked agent session (no actor check: the session is bound to the
	// task). It never creates a claim and skips the write when the claim
	// has more than half a lease left. Returns whether it extended.
	RenewClaimFromSession(ctx context.Context, taskID string) (bool, error)
}

// SentBacks tells whether a back of a review or of a conflict stands on the task, as the
// queue of backs reads it.
type SentBacks interface {
	SentBack(ctx context.Context, t *model.Task) (bool, error)
}
