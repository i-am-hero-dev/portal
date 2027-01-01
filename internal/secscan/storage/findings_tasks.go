package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const (
	fieldWaits = "waits"
	fieldTried = "triedAt"
)

// waitingOrder: the untried first (no triedAt sorts first), then those that failed, the
// one whose last try is the longest ago first.
var waitingOrder = bson.D{{Key: fieldWaits, Value: 1}, {Key: fieldTried, Value: 1}, {Key: fieldFound, Value: 1}, {Key: "_id", Value: 1}}

// keptForFailed is how many places of a full batch go to findings whose task failed.
const keptForFailed = 1

var errNoTenant = errors.New("secscan: a finding is updated only for its tenant")

// Waiting returns up to limit findings of every tenant that wait for their task: the untried,
// oldest first, then those that failed. A place that one group does not fill goes to the other.
// A row without a tenant can never be filed, so it takes none of the places.
func (s *Mongo) Waiting(ctx context.Context, limit int) ([]model.Finding, error) {
	if limit <= 0 { // to MongoDB 0 is no limit
		return nil, nil
	}
	// The failed ones are read first: one that fails between the two reads is not taken twice.
	failed, err := s.waiting(ctx, bson.D{{Key: "$ne", Value: nil}}, limit)
	if err != nil {
		return nil, err
	}
	untried, err := s.waiting(ctx, nil, limit)
	if err != nil {
		return nil, err
	}
	untried = untried[:min(len(untried), limit-min(len(failed), keptForFailed))]
	return append(untried, failed[:min(len(failed), limit-len(untried))]...), nil
}

// waiting returns up to limit waiting findings whose last try is tried, nil = none.
func (s *Mongo) waiting(ctx context.Context, tried any, limit int) ([]model.Finding, error) {
	cur, err := s.findings.Find(ctx, bson.D{{Key: fieldWaits, Value: true}, {Key: fieldTried, Value: tried},
		{Key: fieldTenant, Value: bson.D{{Key: "$nin", Value: bson.A{nil, ""}}}}},
		options.Find().SetSort(waitingOrder[1:]).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find findings that wait for a task: %w", err)
	}
	var out []model.Finding
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode findings that wait for a task: %w", err)
	}
	return out, nil
}

// waitingOne is the filter of one waiting finding of the tenant of ctx.
func waitingOne(ctx context.Context, id bson.ObjectID) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errNoTenant
	}
	return mg.WithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldWaits, Value: true}}), nil
}

// Linked stores the key of the finding's task; a repeat changes nothing.
func (s *Mongo) Linked(ctx context.Context, id bson.ObjectID, key string) error {
	one, err := waitingOne(ctx, id)
	if err != nil {
		return err
	}
	_, err = s.findings.UpdateOne(ctx, one,
		bson.D{{Key: "$set", Value: bson.D{{Key: "taskKey", Value: key}}}, {Key: "$unset", Value: bson.D{{Key: fieldWaits, Value: ""}, {Key: fieldTried, Value: ""}}}})
	if err != nil {
		return fmt.Errorf("link a finding to its task: %w", err)
	}
	return nil
}

// Tried marks that making the finding's task failed at, so it goes behind the others that failed.
func (s *Mongo) Tried(ctx context.Context, id bson.ObjectID, at time.Time) error {
	one, err := waitingOne(ctx, id)
	if err != nil {
		return err
	}
	// $max: the mark of an older try that arrives late does not move the finding forward.
	_, err = s.findings.UpdateOne(ctx, one,
		bson.D{{Key: "$max", Value: bson.D{{Key: fieldTried, Value: at}}}})
	if err != nil {
		return fmt.Errorf("mark a finding tried: %w", err)
	}
	return nil
}
