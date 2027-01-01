package questiontriage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// DailyLimitMicros is 2 USD, the owner's limit for one UTC day. It counts the
// whole installation, not a tenant: there is one key and one bill.
const DailyLimitMicros = 2_000_000

// MongoBudget keeps the day's spending in "question_triage_spend", one
// document per UTC day.
type MongoBudget struct {
	coll  *mongo.Collection
	limit int64
}

var _ Budget = (*MongoBudget)(nil)

// NewMongoBudget is the budget with a limit in millionths of a dollar.
func NewMongoBudget(ses *mg.Session, limit int64) *MongoBudget {
	return &MongoBudget{coll: ses.Collection("question_triage_spend"), limit: limit}
}

func dayID(day time.Time) string { return day.UTC().Format("2006-01-02") }

// Reserve adds the amount to the day if it still fits, in one write, so calls
// at the same time cannot pass the limit together. A full day does not match
// the filter; the upsert then tries to create the day again and the _id
// refuses it. Two first calls of a day can meet the same error: the second try
// finds the document.
func (b *MongoBudget) Reserve(ctx context.Context, day time.Time, amount int64) (bool, error) {
	if amount <= 0 {
		return false, errors.New("question triage: the reserved amount must be positive")
	}
	if amount > b.limit {
		return false, nil
	}
	for range 2 {
		_, err := b.coll.UpdateOne(ctx,
			bson.D{{Key: "_id", Value: dayID(day)}, {Key: "micros", Value: bson.D{{Key: "$lte", Value: b.limit - amount}}}},
			bson.D{{Key: "$inc", Value: bson.D{{Key: "micros", Value: amount}}}},
			options.UpdateOne().SetUpsert(true))
		if err == nil {
			return true, nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return false, fmt.Errorf("reserve question triage money: %w", err)
		}
	}
	return false, nil
}

// Return gives back the unused part of a reservation.
func (b *MongoBudget) Return(ctx context.Context, day time.Time, amount int64) error {
	_, err := b.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: dayID(day)}},
		bson.D{{Key: "$inc", Value: bson.D{{Key: "micros", Value: -amount}}}})
	if err != nil {
		return fmt.Errorf("return question triage money: %w", err)
	}
	return nil
}
