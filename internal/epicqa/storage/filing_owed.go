package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
)

// record matches the round while it has a record of the key that fits cond.
func record(ctx context.Context, roundID bson.ObjectID, key string, cond ...bson.E) (bson.D, error) {
	match := append(bson.D{{Key: "key", Value: key}}, cond...)
	return scoped(ctx, bson.D{{Key: "_id", Value: roundID}, {Key: "filings", Value: bson.D{{Key: "$elemMatch", Value: match}}}})
}

// Marked records that the round owes no mark on its epic any more.
func (s *Store) Marked(ctx context.Context, roundID bson.ObjectID) error {
	f, err := scoped(ctx, bson.D{{Key: "_id", Value: roundID}})
	if err != nil {
		return err
	}
	if _, err = s.col.UpdateOne(ctx, f, bson.D{{Key: "$unset", Value: bson.D{{Key: "markOwed", Value: ""}}}}); err != nil {
		return fmt.Errorf("record the mark of a QA round: %w", err)
	}
	return nil
}

// Owe marks that the task of the pending record is about to be reopened, so the scan comes
// back to it whatever becomes of the record. False: the record is settled; nothing is moved.
func (s *Store) Owe(ctx context.Context, roundID bson.ObjectID, key string, taskID bson.ObjectID) (bool, error) {
	filter, err := record(ctx, roundID, key, bson.E{Key: "state", Value: model.FilingPending})
	if err != nil {
		return false, err
	}
	res, err := s.col.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "filings.$.owed", Value: true}, {Key: "filings.$.taskID", Value: taskID}}}})
	if err != nil {
		return false, fmt.Errorf("mark what a filing record will owe: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// Ack records one effect of the record as done. False: it was recorded before.
func (s *Store) Ack(ctx context.Context, roundID bson.ObjectID, key, effect string) (bool, error) {
	filter, err := record(ctx, roundID, key, bson.E{Key: "sent", Value: bson.D{{Key: "$ne", Value: effect}}})
	if err != nil {
		return false, err
	}
	res, err := s.col.UpdateOne(ctx, filter, bson.D{{Key: "$addToSet", Value: bson.D{{Key: "filings.$.sent", Value: effect}}}})
	if err != nil {
		return false, fmt.Errorf("acknowledge an effect of a filing record: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

// Delivered clears the mark of what a record owes; without it nothing changes.
func (s *Store) Delivered(ctx context.Context, roundID bson.ObjectID, key string) error {
	filter, err := record(ctx, roundID, key, bson.E{Key: "owed", Value: true})
	if err != nil {
		return err
	}
	if _, err := s.col.UpdateOne(ctx, filter, bson.D{{Key: "$unset", Value: bson.D{{Key: "filings.$.owed", Value: ""}}}}); err != nil {
		return fmt.Errorf("clear what a filing record owes: %w", err)
	}
	return nil
}
