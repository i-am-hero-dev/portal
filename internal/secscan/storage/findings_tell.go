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
	fieldTold      = "told"
	fieldTellTried = "tellTriedAt"
)

// tellIndex serves the queue of the outcomes that no task was told yet, of every tenant.
func tellIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys:    bson.D{{Key: fieldHold, Value: 1}, {Key: fieldTold, Value: 1}, {Key: fieldTellTried, Value: 1}, {Key: "_id", Value: 1}},
		Options: options.Index().SetPartialFilterExpression(bson.D{{Key: fieldHold, Value: bson.D{{Key: "$exists", Value: true}}}}),
	}
}

// ToTell returns up to limit findings of every tenant whose hold ended and whose task was not
// told: the untried first, then the one that failed longest ago.
func (s *Mongo) ToTell(ctx context.Context, limit int) ([]model.Finding, error) {
	cur, err := s.findings.Find(ctx, bson.D{
		{Key: fieldHold, Value: bson.D{{Key: "$in", Value: bson.A{model.Held, model.HoldLive, model.HoldUnknown}}}},
		{Key: fieldTold, Value: nil}, // also the outcomes from before this field
		{Key: fieldTenant, Value: bson.D{{Key: "$nin", Value: bson.A{nil, ""}}}},
	}, options.Find().SetSort(bson.D{{Key: fieldTellTried, Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find outcomes to tell: %w", err)
	}
	var out []model.Finding
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode outcomes to tell: %w", err)
	}
	return out, nil
}

// untold matches the finding of the tenant of ctx while nobody marked it told.
func untold(ctx context.Context, id bson.ObjectID) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errNoTenant
	}
	return mg.WithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldTold, Value: nil}}), nil
}

// Told takes the finding out of the queue for good.
func (s *Mongo) Told(ctx context.Context, id bson.ObjectID) error {
	return s.setUntold(ctx, id, bson.E{Key: fieldTold, Value: true})
}

// TellTried marks that telling failed at, so it goes behind the others.
func (s *Mongo) TellTried(ctx context.Context, id bson.ObjectID, at time.Time) error {
	// $max: the mark of an older try that arrives late does not move the finding forward.
	return s.markUntold(ctx, id, "$max", bson.E{Key: fieldTellTried, Value: at})
}

func (s *Mongo) setUntold(ctx context.Context, id bson.ObjectID, set bson.E) error {
	return s.markUntold(ctx, id, opSet, set)
}

func (s *Mongo) markUntold(ctx context.Context, id bson.ObjectID, op string, set bson.E) error {
	one, err := untold(ctx, id)
	if err != nil {
		return err
	}
	if _, err = s.findings.UpdateOne(ctx, one, bson.D{{Key: op, Value: bson.D{set}}}); err != nil {
		return fmt.Errorf("mark the outcome of a finding (%s): %w", set.Key, err)
	}
	return nil
}
