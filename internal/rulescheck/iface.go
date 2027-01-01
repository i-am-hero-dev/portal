package rulescheck

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Queue keeps the jobs. Every write of it is one conditional update.
type Queue interface {
	// Add stores j, or returns the job of the same identity as it is.
	Add(ctx context.Context, j *Job) (*Job, error)
	// Take gives rn the oldest waiting job of one of repos, ErrNoJob when there is none.
	Take(ctx context.Context, rn *model.Runner, repos []string, now time.Time) (*Job, error)
	// Untake takes back a grant that no machine was told of; no change when the job moved on.
	Untake(ctx context.Context, j *Job) error
	// Expire ends the silent tries of all jobs.
	Expire(ctx context.Context, now time.Time) error
	// Report stores what rn says under its lease, ErrNotYours for any other.
	Report(ctx context.Context, rn *model.Runner, id bson.ObjectID, r *proto.RulesReport, now time.Time) error
}
