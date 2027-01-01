package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// DescriptionHistoryStorage persists description edits (append-only).
type DescriptionHistoryStorage interface {
	Create(ctx context.Context, change *model.DescriptionChange) error
	FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.DescriptionChange, error)
	EnsureIndexes(ctx context.Context) error
}

// CommentStorage defines the comment persistence operations.
type CommentStorage interface {
	// Create stores a new comment, under its ID when it has one: ErrCommentExists
	// when that is taken, also by a deleted comment.
	Create(ctx context.Context, comment *model.Comment) error
	FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Comment, error)
	// SetReviewSHA sets review.sha of a review comment that has none, or that one.
	SetReviewSHA(ctx context.Context, id bson.ObjectID, sha string) error
	// SetReviewLate sets review.late of a review comment that has no sha.
	SetReviewLate(ctx context.Context, id bson.ObjectID) error
	// SetReviewTakesBack sets review.takesBack of a review comment that has no sha.
	SetReviewTakesBack(ctx context.Context, id bson.ObjectID, sha string) error
	// SetReviewFiled sets review.followUpTask of a review comment and, when not empty, its text.
	SetReviewFiled(ctx context.Context, id bson.ObjectID, key, body string) error
	// CountNotByUserSince counts the task's live comments written after since
	// by an author that is not the owner (agent or system), in the database,
	// without reading any comment.
	CountNotByUserSince(ctx context.Context, taskID bson.ObjectID, since time.Time) (int, error)
	SoftDelete(ctx context.Context, id bson.ObjectID) error
	// MoveToTask re-points the live comments of from at to and sets
	// mergedFrom to fromKey where it is still empty.
	MoveToTask(ctx context.Context, from, to bson.ObjectID, fromKey string) (int64, error)
	EnsureIndexes(ctx context.Context) error
}

// StatusCounter counts tasks by the status they have in their workflow.
type StatusCounter interface {
	// CountWorkStatuses counts the tasks of a project, subtasks too, by
	// Task.WorkStatus: a task on hold counts for the status it goes back to.
	CountWorkStatuses(ctx context.Context, projectID bson.ObjectID) (map[string]int, error)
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
	// SoftDeleteByProject soft-deletes every task of a project, subtasks too.
	SoftDeleteByProject(ctx context.Context, projectID bson.ObjectID) error
	NextNumber(ctx context.Context, projectID bson.ObjectID) (int64, error)
	// AddReference atomically appends a reference to the task's references array.
	AddReference(ctx context.Context, taskID bson.ObjectID, ref *model.Reference) error
	// RemoveReference atomically removes a reference by URL from the task's references array.
	RemoveReference(ctx context.Context, taskID bson.ObjectID, url string) error
	// SetTag adds the key:value pair unless the task already has it.
	SetTag(ctx context.Context, taskID bson.ObjectID, tag model.TagPair, by, byID string) error
	// RemoveTag removes tag.Key:tag.Value, or all values of tag.Key when
	// tag.Value is empty; NotFound if nothing matched.
	RemoveTag(ctx context.Context, taskID bson.ObjectID, tag model.TagPair, by, byID string) error
	// SetClaim atomically sets the claim when the task is unclaimed, the
	// claim has expired, or it belongs to the same actor. Returns false when
	// another actor holds an active claim.
	SetClaim(ctx context.Context, taskID bson.ObjectID, claim *model.Claim, now time.Time) (bool, error)
	// ClearClaim removes the claim if it belongs to actorID or to the same
	// owner (person), or any claim when force.
	ClearClaim(ctx context.Context, taskID bson.ObjectID, actorID, ownerID string, force bool) error
	// ClearClaimExact removes the claim only while it still has this holder
	// and ClaimedAt; ErrClaimNotHeld when the claim changed.
	ClearClaimExact(ctx context.Context, taskID bson.ObjectID, actorID string, claimedAt time.Time) error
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
