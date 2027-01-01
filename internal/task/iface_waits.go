package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The services ask their storage for these by type assertion: what only the
// reasons of a hold need is no part of Storage or CommentStorage.

// HoldReader finds the tasks a change may put on hold or take off it.
type HoldReader interface {
	// FindWaitingFor returns the ids of the open tasks that depend on the
	// task or were put on hold for it.
	FindWaitingFor(ctx context.Context, id bson.ObjectID) ([]bson.ObjectID, error)
	// FindMayBeHeldAnywhere returns id and tenant of the open tasks of all
	// tenants that are on hold or have something to wait for.
	FindMayBeHeldAnywhere(ctx context.Context) ([]*model.Task, error)
	// FindAllHeld returns the ids of the tasks of the tenant that are on hold.
	FindAllHeld(ctx context.Context) ([]bson.ObjectID, error)
}

// ReviewVerdicts reads the review verdicts of tasks.
type ReviewVerdicts interface {
	FindReviewVerdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error)
}

// ReviewedComments is the comment storage that also finds the review verdicts.
type ReviewedComments interface {
	CommentStorage
	ReviewVerdicts
}

// WaitReader reads what a task waits for and the tasks it depends on.
type WaitReader interface {
	FindWaitFields(ctx context.Context, reviewed, others []bson.ObjectID) ([]*model.Task, error)
	FindTaskStates(ctx context.Context, keys []string, ids []bson.ObjectID) ([]*model.Task, error)
}

// PersonTasks finds the tasks of a person who left the tenant.
type PersonTasks interface {
	ClaimedFor(ctx context.Context, person string, now time.Time) ([]*model.Task, error)
	AssignedTo(ctx context.Context, person string) ([]*model.Task, error)
	Unassign(ctx context.Context, id bson.ObjectID, person string) (bool, error)
}
