package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/epicqa/model"
)

// Settle moves the pending record of the key to filed or cancelled, once: a record that
// was moved already changes nothing and reports false. f is the new record without its
// key and kind; the round's state is never touched.
func (s *Store) Settle(ctx context.Context, roundID bson.ObjectID, key string, f *model.Filing, at time.Time) (bool, error) {
	filter, err := scoped(ctx, bson.D{{Key: "_id", Value: roundID}, {Key: "filings", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "key", Value: key}, {Key: "state", Value: model.FilingPending},
	}}}}})
	if err != nil {
		return false, err
	}
	set := bson.D{{Key: "filings.$.state", Value: f.State}, {Key: "filings.$.at", Value: at}}
	for _, e := range []bson.E{{Key: "taskID", Value: f.TaskID}, {Key: "epicID", Value: f.EpicID}} {
		if e.Value.(*bson.ObjectID) != nil {
			set = append(set, bson.E{Key: "filings.$." + e.Key, Value: e.Value})
		}
	}
	if f.Owed {
		set = append(set, bson.E{Key: "filings.$.owed", Value: true})
	}
	if f.QuestionID != "" {
		set = append(set, bson.E{Key: "filings.$.questionID", Value: f.QuestionID})
	}
	if f.Reason != "" {
		set = append(set, bson.E{Key: "filings.$.reason", Value: f.Reason})
	}
	res, err := s.col.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}})
	if err != nil {
		return false, fmt.Errorf("settle a filing record: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

// Waiting are rounds of every tenant that have a pending or an owing record, those tried longest ago
// first (never tried before all). It is for the scan: its other query, of the tasks changed
// within a day, does not limit it.
func (s *Store) Waiting(ctx context.Context, limit int) ([]model.Round, error) {
	waits := bson.D{{Key: "$or", Value: bson.A{bson.D{{Key: "filings.state", Value: model.FilingPending}}, bson.D{{Key: "filings.owed", Value: true}}, bson.D{{Key: "markOwed", Value: true}}}}}
	cur, err := s.col.Find(ctx, waits,
		options.Find().SetSort(bson.D{{Key: "filingTriedAt", Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit)).SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "endedAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the rounds that wait for their filing: %w", err)
	}
	var out []model.Round
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read the rounds that wait for their filing: %w", err)
	}
	return out, nil
}

// ByID is the round of the tenant in ctx.
func (s *Store) ByID(ctx context.Context, id bson.ObjectID) (*model.Round, error) {
	return s.one(ctx, bson.D{{Key: "_id", Value: id}})
}

// Records are the records of the epic that are not cancelled, each with its round: pending
// ones with their kind and filed ones with their destination. Only of the tenant in ctx; it
// reads with ctx, so inside a MongoDB transaction it reads in that transaction.
func (s *Store) Records(ctx context.Context, epicID bson.ObjectID) ([]model.Record, error) {
	f, err := scoped(ctx, bson.D{{Key: "epicID", Value: epicID}, {Key: "filings.state", Value: bson.D{{Key: "$in", Value: bson.A{model.FilingPending, model.FilingFiled}}}}})
	if err != nil {
		return nil, err
	}
	cur, err := s.col.Find(ctx, f, options.Find().SetSort(bson.D{{Key: "number", Value: 1}}).SetProjection(bson.D{{Key: "number", Value: 1}, {Key: "filings", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the filing records of the epic: %w", err)
	}
	var rounds []model.Round
	if err = cur.All(ctx, &rounds); err != nil {
		return nil, fmt.Errorf("read the filing records of the epic: %w", err)
	}
	var out []model.Record
	for i := range rounds {
		for _, r := range rounds[i].Filings {
			if r.State != model.FilingCancelled {
				out = append(out, model.Record{Round: rounds[i].Number, RoundID: rounds[i].ID, Filing: r})
			}
		}
	}
	return out, nil
}

// Unsettled are Records without their rounds.
func (s *Store) Unsettled(ctx context.Context, epicID bson.ObjectID) ([]model.Filing, error) {
	records, err := s.Records(ctx, epicID)
	if err != nil {
		return nil, err
	}
	var out []model.Filing
	for i := range records {
		out = append(out, records[i].Filing)
	}
	return out, nil
}

// Tried records that a filing of the round began; it orders Waiting.
func (s *Store) Tried(ctx context.Context, roundID bson.ObjectID, at time.Time) error {
	f, err := scoped(ctx, bson.D{{Key: "_id", Value: roundID}})
	if err != nil {
		return err
	}
	if _, err = s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: bson.D{{Key: "filingTriedAt", Value: at}}}}); err != nil {
		return fmt.Errorf("record the try of a filing: %w", err)
	}
	return nil
}
