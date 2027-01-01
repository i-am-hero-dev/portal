// Package epicqa checks a finished epic as a whole: a model that built none of it walks
// the running app against the frozen contract of the epic. This package owns the rounds
// and their results. When a round starts and what becomes of its findings is not here.
package epicqa

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/errx"
)

// Errors of the domain.
var (
	ErrNotFound = errx.NotFound("no QA round")
	// ErrTaken: another round of the epic has the number or is walking.
	ErrTaken = errx.Conflict("another QA round of the epic was started at this moment")
	// ErrStale: see Stale, which says why.
	ErrStale = errx.Conflict("the result is stale and nothing of it is kept")
	ErrOver  = errx.Conflict("this QA round is over")
)

// Stale is ErrStale with the reason for the walker.
func Stale(why string) error {
	return errx.Conflict(why).Wrap(ErrStale)
}

// Storage keeps the rounds. ctx carries the tenant.
type Storage interface {
	// Add stores a new round, or returns ErrTaken.
	Add(ctx context.Context, r *model.Round) error
	// Latest is the newest round of the epic; checked: the newest whose result counts.
	// ErrNotFound when there is none.
	Latest(ctx context.Context, epicID bson.ObjectID, checked bool) (*model.Round, error)
	// ByRun is the round that the run walks, or ErrNotFound.
	ByRun(ctx context.Context, runID bson.ObjectID) (*model.Round, error)
	// End ends the round while it is walking. False: it had ended.
	End(ctx context.Context, id bson.ObjectID, e *model.End, at time.Time) (bool, error)
	// Unsettled are the filing records of the epic that are pending or filed, over all its
	// rounds; with the caller's ctx, so inside a transaction it reads in it.
	Unsettled(ctx context.Context, epicID bson.ObjectID) ([]model.Filing, error)
}
