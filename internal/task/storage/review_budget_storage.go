// Package storage — review_budget_storage.go keeps the daily cap on the model
// calls of the PRD review in the "prd_review_budget" collection: one document
// per tenant and UTC day that lists who holds the day's slots.
package storage

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// opExists is the operator spelled once, for the room check of Reserve.
const opExists = "$exists"

// ReviewBudgetStorage hands out the day's review slots. Counting the reviewed
// tasks instead would let parallel workflows read the same count and all go
// ahead; a slot list that grows only while it is below the limit, in one
// write, cannot be overrun. Slots belong to named holders so that a retried
// reserve or release is harmless.
type ReviewBudgetStorage struct {
	coll *mongo.Collection
}

// NewReviewBudgetStorage creates the storage.
func NewReviewBudgetStorage(session *mg.Session) *ReviewBudgetStorage {
	return &ReviewBudgetStorage{coll: session.Collection("prd_review_budget")}
}

// EnsureIndexes creates the unique key that makes "one counter per tenant and
// day" true; Reserve relies on it to tell a full day from a missing one.
func (s *ReviewBudgetStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "day", Value: 1}},
		Options: options.Index().SetName("tenant_day").SetUnique(true),
	}})
	if err != nil {
		return fmt.Errorf("ensure review budget indexes: %w", err)
	}
	return nil
}

// dayKey is the UTC date a counter belongs to.
func dayKey(day time.Time) string { return day.UTC().Format("2006-01-02") }

// Reserve takes one slot of the tenant's day for the named holder and reports
// whether the holder has one. A holder is the identity of one piece of work
// (see taskreview.Holder): it is stored in the day's `holders` array, so a
// retried activity that reserves again with the same id finds its slot and
// takes no second one.
//
// The write matches the day's counter when the holder is already in it, or
// when the array has room (no element at index limit-1; $expr is not allowed in
// an upsert filter). When neither is true
// the filter matches nothing, the upsert tries to insert the same tenant and
// day, and the unique index refuses it: that duplicate-key error means "full".
// The one other way to meet it is two first reservations of a day racing to
// create the counter; the loser asks again and now finds the counter.
func (s *ReviewBudgetStorage) Reserve(ctx context.Context, day time.Time, limit int, holder string) (bool, error) {
	tenantID := tenant.Get(ctx)
	if tenantID == "" {
		return false, errx.Unauthorized("no tenant in the context")
	}
	if holder == "" || limit < 1 {
		return false, errx.Validation("a review slot needs a holder and a positive limit")
	}
	filter := bson.D{
		{Key: "tenantID", Value: tenantID}, {Key: "day", Value: dayKey(day)},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "holders", Value: holder}},
			bson.D{{Key: "holders." + strconv.Itoa(limit-1), Value: bson.D{{Key: opExists, Value: false}}}},
		}},
	}
	update := bson.D{{Key: "$addToSet", Value: bson.D{{Key: "holders", Value: holder}}}}
	for attempt := 0; attempt < 2; attempt++ {
		err := s.coll.FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetUpsert(true)).Err()
		switch {
		case err == nil, errors.Is(err, mongo.ErrNoDocuments): // ErrNoDocuments: the counter was created by this call
			return true, nil
		case mongo.IsDuplicateKeyError(err):
			continue
		default:
			return false, fmt.Errorf("reserve a review slot: %w", err)
		}
	}
	return false, nil
}

// Release gives the holder's slot back, for a reservation whose model call
// never happened. It removes exactly that holder, so a second release (a retry)
// changes nothing and can never free the slot of other work.
func (s *ReviewBudgetStorage) Release(ctx context.Context, day time.Time, holder string) error {
	tenantID := tenant.Get(ctx)
	if tenantID == "" {
		return errx.Unauthorized("no tenant in the context")
	}
	_, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "tenantID", Value: tenantID}, {Key: "day", Value: dayKey(day)}},
		bson.D{{Key: "$pull", Value: bson.D{{Key: "holders", Value: holder}}}})
	if err != nil {
		return fmt.Errorf("release a review slot: %w", err)
	}
	return nil
}
