// Package pace says how a project is doing: how long its work takes to go live, how much
// of it is repair, and how much was taken back, this week against the week before. It
// counts from iamhero's own records, because commit subjects say nothing about it: most
// "fix" commits answer a review inside one task, and a rollback makes no commit.
package pace

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/pace/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ErrNotCounted: the project has no row yet.
var ErrNotCounted = errx.NotFound("the pace of this project was not counted yet")

// Tasks reads the tasks that a count is made of. ctx carries the tenant.
type Tasks interface {
	// MovedAroundDone returns the tasks of the project that were done or opened again,
	// also from cancelled, at or after since, with only their type and status history. Deleted ones are left out.
	MovedAroundDone(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]taskmodel.Task, error)
}

// Deliveries reads what of the tasks is on production (delivery storage).
type Deliveries interface {
	ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]deliverymodel.Delivery, error)
}

// Rollbacks reads the marks that rollbacks of production left (release storage).
type Rollbacks interface {
	// Rollbacks returns when each rollback of the project was first told of, one time for
	// one RollbackID, for those at or after since.
	Rollbacks(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]time.Time, error)
}

// Store keeps one row per project and day. ctx carries the tenant.
type Store interface {
	// Put stores the row of its day. A row that was counted later stays: then nothing
	// is written, which is no error.
	Put(ctx context.Context, row *model.Row) error
	// Latest returns the row of the newest day, or ErrNotCounted.
	Latest(ctx context.Context, projectID bson.ObjectID) (*model.Row, error)
}
