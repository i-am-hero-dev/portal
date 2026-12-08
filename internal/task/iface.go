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
	ErrTaskNotFound      = errx.NotFound("task not found")
	ErrTaskTitleRequired = errx.Validation("task title is required")
	ErrTaskTitleTooLong  = errx.Validation("task title must be 200 characters or less")
	ErrInvalidTaskType   = errx.Validation("invalid task type: must be one of feature, bug, refactor, chore, research, docs")
	ErrInvalidPriority   = errx.Validation("invalid priority: must be one of low, medium, high, critical")
	ErrInvalidStatus     = errx.Validation("invalid status: not in project workflow")
	ErrCancelReason      = errx.Validation("a reason is required to cancel a task (max 500 characters)")
	ErrAlreadyCancelled  = errx.Validation("task is already cancelled")
	ErrInvalidTransition = errx.Validation("invalid status transition")
	// Someday/maybe (HERO-147).
	ErrSomedayClaim        = errx.Validation("a someday task cannot be claimed: move it to todo first (that is the decision to do it)")
	ErrSomedayClosed       = errx.Validation("a done or cancelled task cannot go to someday: reopen it first")
	ErrSomedayHeld         = errx.Conflict("task is claimed: release it before moving it to someday")
	ErrSomedayReason       = errx.Validation("a reason is required to park started work in someday (max 500 characters)")
	ErrAlreadySomeday      = errx.Validation("task is already in someday")
	ErrSubtaskNesting      = errx.Validation("subtasks can be nested at most 4 levels deep")
	ErrParentNotFound      = errx.NotFound("parent task not found")
	ErrCircularDependency  = errx.Validation("circular dependency detected")
	ErrCommentNotFound     = errx.NotFound("comment not found")
	ErrCommentBodyRequired = errx.Validation("comment body is required")
	ErrCommentBodyTooLong  = errx.Validation("comment body must be 10000 characters or less")
	ErrTaskClaimed         = errx.Conflict("task is claimed by another agent")
	ErrClaimNotHeld        = errx.Conflict("you do not hold the claim on this task")
	ErrInvalidCommentType  = errx.Validation("invalid comment type: must be one of note, progress, blocker, review, system")
)

// CreateInput holds the data needed to create a task.
type CreateInput struct {
	// SecretTaint: created by an agent run that got run secrets (HERO-290);
	// the task's webhooks then go out with ids only.
	SecretTaint  bool
	ProjectID    string
	ParentTaskID string // optional — empty means root task
	Title        string
	Description  string
	Type         string // defaults to "chore" if empty
	Priority     string // defaults to "medium" if empty
	AssigneeID   string // empty = unassigned
	DeferUntil   string // optional, same formats as UpdateInput.DeferUntil
	DueAt        string // optional
	Flagged      bool
	Links        []model.Link  // optional, validated by model.NormalizeLinks
	Source       *model.Source // optional: where the task came from, validated by model.NormalizeSource
}

// UpdateInput holds the data for updating a task.
// Pointer fields indicate optional updates — nil means "don't change".
type UpdateInput struct {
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
	DueAt      *string
	Flagged    *bool
	// Checkoff sets Status directly, ignoring the project's transition rules
	// (the status must still exist in the workflow). Used by the GTD
	// "complete"/"reopen" checkbox; dependencies are still enforced.
	Checkoff bool
	// CloseWithOpenSubtasks confirms a move to done while subtasks are open
	// (HERO-131); without it such a move fails with *OpenSubtasksError.
	CloseWithOpenSubtasks bool
	// HandOverUnreported confirms a move to review while scenarios are not
	// answered by the latest report (HERO-142).
	HandOverUnreported bool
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
	// Links replaces the whole link list: nil = don't change, empty = clear.
	Links *[]model.Link
	// Source replaces the task's source as a whole: nil = don't change, a
	// value = set (validated by model.NormalizeSource; fields not sent are
	// dropped, send the whole object). ClearSource removes it; the two
	// together are a validation error. An explicit flag is used instead of
	// "empty object clears" so a half-filled form can never wipe a source.
	Source      *model.Source
	ClearSource bool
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
	// Release drops the context actor's claim; a user may release any claim.
	Release(ctx context.Context, taskID string) (*model.Task, error)
	// RenewClaimFromSession extends the task's active claim on behalf of a
	// hooked agent session (no actor check: the session is bound to the
	// task). It never creates a claim and skips the write when the claim
	// has more than half a lease left. Returns whether it extended.
	RenewClaimFromSession(ctx context.Context, taskID string) (bool, error)
}

// CommentService defines the comment business logic.
type CommentService interface {
	// Create adds a plain note (type "note").
	Create(ctx context.Context, taskID, body string) (*model.Comment, error)
	// CreateTyped adds a comment of the given type (note, progress, blocker,
	// review, system). The author is taken from the context actor.
	CreateTyped(ctx context.Context, taskID, body, commentType string) (*model.Comment, error)
	// CreateReport adds an agent progress report (type "report") with its
	// structured fields; the body is the report as markdown.
	CreateReport(ctx context.Context, taskID string, r *model.Report) (*model.Comment, error)
	// CreateReview adds a review (type "review", HERO-225) with its
	// markdown as the body.
	CreateReview(ctx context.Context, taskID string, r *model.Review) (*model.Comment, error)
	ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error)
	Delete(ctx context.Context, commentID string) error
	// MoveToTask moves every comment of fromID onto toID, marking each with
	// fromKey (MergedFrom). Used by merge; returns how many moved.
	MoveToTask(ctx context.Context, fromID, toID, fromKey string) (int64, error)
}

// DescriptionHistoryStorage persists description edits (append-only).
type DescriptionHistoryStorage interface {
	Create(ctx context.Context, change *model.DescriptionChange) error
	FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.DescriptionChange, error)
	EnsureIndexes(ctx context.Context) error
}

// CommentStorage defines the comment persistence operations.
type CommentStorage interface {
	Create(ctx context.Context, comment *model.Comment) error
	FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Comment, error)
	SoftDelete(ctx context.Context, id bson.ObjectID) error
	// MoveToTask re-points the live comments of from at to and sets
	// mergedFrom to fromKey where it is still empty.
	MoveToTask(ctx context.Context, from, to bson.ObjectID, fromKey string) (int64, error)
	EnsureIndexes(ctx context.Context) error
}

// Storage defines the task persistence operations.
type Storage interface {
	Create(ctx context.Context, task *model.Task) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
	FindByKey(ctx context.Context, key string) (*model.Task, error)
	FindByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error)
	// FindByParentID returns subtasks of a parent task sorted by dependencyOrder ASC.
	FindByParentID(ctx context.Context, parentID bson.ObjectID) ([]*model.Task, error)
	// CountByParentAndStatus counts subtasks of a parent that are NOT in the given status.
	// Used to check if all subtasks are "done" for auto-completion.
	CountByParentAndStatus(ctx context.Context, parentID bson.ObjectID, status string) (int64, error)
	Update(ctx context.Context, task *model.Task) error
	SoftDelete(ctx context.Context, id bson.ObjectID) error
	NextNumber(ctx context.Context, projectID bson.ObjectID) (int64, error)
	// AddReference atomically appends a reference to the task's references array.
	AddReference(ctx context.Context, taskID bson.ObjectID, ref *model.Reference) error
	// RemoveReference atomically removes a reference by URL from the task's references array.
	RemoveReference(ctx context.Context, taskID bson.ObjectID, url string) error
	// SetTag adds the key:value pair unless the task already has it.
	SetTag(ctx context.Context, taskID bson.ObjectID, tag model.TagPair, by string) error
	// RemoveTag removes tag.Key:tag.Value, or all values of tag.Key when
	// tag.Value is empty; NotFound if nothing matched.
	RemoveTag(ctx context.Context, taskID bson.ObjectID, tag model.TagPair, by string) error
	// SetClaim atomically sets the claim when the task is unclaimed, the
	// claim has expired, or it belongs to the same actor. Returns false when
	// another actor holds an active claim.
	SetClaim(ctx context.Context, taskID bson.ObjectID, claim *model.Claim, now time.Time) (bool, error)
	// ClearClaim removes the claim if it belongs to actorID or to the same
	// owner (person), or any claim when force.
	ClearClaim(ctx context.Context, taskID bson.ObjectID, actorID, ownerID string, force bool) error
	// AddLink pushes one link (or updates the one with the same URL) and
	// logs the addition, in one update; RemoveLink pulls it by URL.
	AddLink(ctx context.Context, taskID bson.ObjectID, l model.Link, log model.LinkChange) error
	RemoveLink(ctx context.Context, taskID bson.ObjectID, url string, log model.LinkChange) error
	// AppendClaimEvent pushes a claim/release entry to the task's claim
	// log, keeping the last model.MaxClaimLog.
	AppendClaimEvent(ctx context.Context, taskID bson.ObjectID, ev model.ClaimEvent) error
	// RenewClaim moves an active claim's expiry to until when that is later
	// than the current one; false when there is no active claim to extend.
	RenewClaim(ctx context.Context, taskID bson.ObjectID, now, until time.Time) (bool, error)
	// FindCompletedSince returns tasks that transitioned to "done" after the given timestamp.
	// Used by context recovery to show tasks completed during user absence.
	FindCompletedSince(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]*model.Task, error)
	// FindCreatedSince returns tasks created after the given timestamp.
	FindCreatedSince(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]*model.Task, error)
	// FindStale returns in-progress tasks whose last status change is older than staleDays.
	FindStale(ctx context.Context, projectID bson.ObjectID, staleDays int) ([]*model.Task, error)
	// FindStaleByStatus returns tasks in the given status where lastStatusChangeAt
	// is older than the cutoff time. Uses the denormalized lastStatusChangeAt field
	// for index-backed queries (not $arrayElemAt on StatusHistory).
	FindStaleByStatus(ctx context.Context, projectID bson.ObjectID, status string, olderThan time.Time) ([]*model.Task, error)
	// MarkStale atomically sets staleAt and daysSinceLastChange on a task.
	// Does NOT touch other fields — uses targeted $set for cross-domain safety.
	MarkStale(ctx context.Context, taskID bson.ObjectID, staleAt time.Time, daysSinceLastChange int) error
	// ClearStale atomically removes staleAt and daysSinceLastChange from a task.
	// Called when a stale task receives activity (status change, comment).
	ClearStale(ctx context.Context, taskID bson.ObjectID) error
	// FindStaleByProject returns all stale tasks in a project (where staleAt != nil),
	// sorted by daysSinceLastChange descending (most stale first).
	FindStaleByProject(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error)
	EnsureIndexes(ctx context.Context) error
	// FindWorkingSet returns open tasks plus tasks completed since doneSince,
	// across all projects (subtasks included) — input of the GTD views.
	FindWorkingSet(ctx context.Context, doneSince time.Time) ([]*model.Task, error)
	// CountSubtasks returns done/total direct, non-deleted subtasks per
	// parent hex ID, over all subtasks (not only the working set).
	CountSubtasks(ctx context.Context, parentIDs []bson.ObjectID) (map[string]model.SubtaskCount, error)
	// CountProjectSteps returns done/total top-level, non-deleted tasks per
	// project hex ID (subtasks are part of their parent's step).
	CountProjectSteps(ctx context.Context, projectIDs []bson.ObjectID) (map[string]model.SubtaskCount, error)
	// EnsureRecoveryIndexes creates indexes for FindCompletedSince, FindCreatedSince,
	// and FindStale queries. Called during startup alongside EnsureIndexes.
	EnsureRecoveryIndexes(ctx context.Context) error
}
