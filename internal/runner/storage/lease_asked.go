package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

const fieldLastLeaseAt = "lastLeaseAt"

// AskedForWork notes that the runner asked for work at that time. An older time never
// replaces a newer one: the requests of two processes can be stored in any order.
func (s *MongoStorage) AskedForWork(ctx context.Context, id bson.ObjectID, at time.Time) error {
	if _, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}},
		bson.D{{Key: "$max", Value: bson.D{{Key: fieldLastLeaseAt, Value: at}}}}); err != nil {
		return fmt.Errorf("note a request for work: %w", err)
	}
	return nil
}

// ExpectedToTake returns the machine that a queued run waited for: its own one, also
// when it was revoked, or else the machine of its person that asked for work last. Nil
// when there is none. The tenant is that of the run: a workflow has no session.
func (s *MongoStorage) ExpectedToTake(ctx context.Context, r *model.Run) (*model.Runner, error) {
	filter := bson.D{{Key: "tenantID", Value: r.TenantID}}
	if r.PinnedRunnerID != nil {
		filter = append(filter, bson.E{Key: "_id", Value: *r.PinnedRunnerID})
	} else {
		filter = append(filter, mg.OwnerMatch(r.TenantID, r.Owner()), bson.E{Key: fieldRevokedAt, Value: nil})
	}
	var rn model.Runner
	err := s.coll.FindOne(ctx, filter, options.FindOne().
		SetSort(bson.D{{Key: fieldLastLeaseAt, Value: -1}, {Key: "lastSeenAt", Value: -1}}).
		SetProjection(bson.D{{Key: "name", Value: 1}, {Key: fieldLastLeaseAt, Value: 1}, {Key: "lastSeenAt", Value: 1}, {Key: fieldRevokedAt, Value: 1}})).Decode(&rn)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // no machine is an answer, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("find the machine a run waited for: %w", err)
	}
	return &rn, nil
}
