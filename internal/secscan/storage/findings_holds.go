package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const (
	fieldHold       = "hold"
	fieldHoldLookAt = "holdLookAt"
)

// holdIndex serves the two queues of the holds, of every tenant.
func holdIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys:    bson.D{{Key: fieldHold, Value: 1}, {Key: fieldHoldLookAt, Value: 1}, {Key: "_id", Value: 1}},
		Options: options.Index().SetPartialFilterExpression(bson.D{{Key: fieldHold, Value: bson.D{{Key: "$exists", Value: true}}}}),
	}
}

// HoldQueue returns up to limit findings of every tenant in the state, the one looked at
// longest ago first. One that waits for its task, or has no tenant, is in no queue.
func (s *Mongo) HoldQueue(ctx context.Context, state string, limit int) ([]model.Finding, error) {
	cur, err := s.findings.Find(ctx, bson.D{{Key: fieldHold, Value: state}, {Key: fieldWaits, Value: bson.D{{Key: "$ne", Value: true}}},
		{Key: fieldTenant, Value: bson.D{{Key: "$nin", Value: bson.A{nil, ""}}}}},
		options.Find().SetSort(bson.D{{Key: fieldHoldLookAt, Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find findings to hold: %w", err)
	}
	var out []model.Finding
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode findings to hold: %w", err)
	}
	return out, nil
}

// inHold matches the finding only while it is in the state that the caller read.
// It runs in an activity: a missing tenant is an error, never a panic or a write of any tenant.
func inHold(ctx context.Context, id bson.ObjectID, state string) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errNoTenant
	}
	return mg.WithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldHold, Value: state}}), nil
}

// DecideHold moves the finding from one state to another, with the mark of a held one.
// False: somebody else moved it, and what the caller found out is void.
func (s *Mongo) DecideHold(ctx context.Context, id bson.ObjectID, from, to string, mark *bson.ObjectID) (bool, error) {
	set := bson.D{{Key: fieldHold, Value: to}}
	if mark != nil {
		set = append(set, bson.E{Key: "holdID", Value: *mark})
	}
	one, err := inHold(ctx, id, from)
	if err != nil {
		return false, err
	}
	res, err := s.findings.UpdateOne(ctx, one, bson.D{{Key: opSet, Value: set}})
	if err != nil {
		return false, fmt.Errorf("move the hold of a finding to %s: %w", to, err)
	}
	return res.MatchedCount == 1, nil
}

// LookedAtHold puts the finding to the back of its queue, while it is still in it.
func (s *Mongo) LookedAtHold(ctx context.Context, id bson.ObjectID, state string, at time.Time) error {
	one, err := inHold(ctx, id, state)
	if err != nil {
		return err
	}
	_, err = s.findings.UpdateOne(ctx, one, bson.D{{Key: opSet, Value: bson.D{{Key: fieldHoldLookAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("mark a look for the hold of a finding: %w", err)
	}
	return nil
}
