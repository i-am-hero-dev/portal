package reaction

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/utc"
)

const (
	fieldCancelled = "cancelled"
	fieldEarlier   = "earlier"

	// AnswerTime is how long the hub may take to store an accepted verdict.
	AnswerTime = 30 * time.Second
	// acceptedFor is how long an accepted verdict keeps its review from being cancelled. It
	// is longer than AnswerTime, so a verdict is stored or given up before a cancel gets in.
	acceptedFor = time.Minute
)

// Accept notes that a verdict of runID is being stored, unless its review was cancelled or
// its record replaced.
// From then on Cancel is refused, until acceptedFor is over.
func (s *Store) Accept(ctx context.Context, id, runID bson.ObjectID) (bool, error) {
	return s.update(ctx, bson.D{{Key: "_id", Value: id}, current(), {Key: "attempts", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "runID", Value: runID}, {Key: fieldCancelled, Value: bson.D{{Key: "$ne", Value: true}}},
	}}}}}, bson.D{{Key: "$set", Value: bson.D{{Key: "attempts.$.acceptedAt", Value: utc.Now()}}}})
}

// AnswerLate takes the answer of runID in comment, unless its review was cancelled or its
// record replaced: one write, so the hub and the sweep agree. One taken before stays taken.
func (s *Store) AnswerLate(ctx context.Context, id, runID, comment bson.ObjectID) (bool, error) {
	ok, err := s.update(ctx, bson.D{{Key: "_id", Value: id}, current(), {Key: "attempts", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "runID", Value: runID}, {Key: fieldCancelled, Value: bson.D{{Key: "$ne", Value: true}}},
	}}}}}, bson.D{{Key: "$addToSet", Value: bson.D{{Key: "attempts.$.answeredLate", Value: comment}}}})
	if err != nil || ok {
		return ok, err
	}
	r, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	return r.TookLate(runID, comment), nil
}

// Cancel marks the attempt of runID as Cancelled and ends it, when it was not over yet.
// An attempt that is over, or whose record was replaced, can still get a late verdict, so it
// is marked too. False: the record has its verdict, or one was accepted just now.
func (s *Store) Cancel(ctx context.Context, id, runID bson.ObjectID, why string) (bool, error) {
	now := utc.Now()
	of := func(over bool) bson.D {
		return bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: bson.D{{Key: "$nin", Value: bson.A{StateOK, StateBack}}}},
			{Key: "attempts", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
				{Key: "runID", Value: runID}, {Key: "problem", Value: bson.D{{Key: "$exists", Value: over}}},
				{Key: "acceptedAt", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gt", Value: now.Add(-acceptedFor)}}}}},
			}}}}}
	}
	mark := bson.D{{Key: "attempts.$." + fieldCancelled, Value: true}, {Key: "updatedAt", Value: now}}
	ok, err := s.update(ctx, of(false), bson.D{{Key: "$set", Value: append(bson.D{{Key: "attempts.$.problem", Value: why}}, mark...)}})
	if err != nil || ok {
		return ok, err
	}
	return s.update(ctx, of(true), bson.D{{Key: "$set", Value: mark}})
}

// startOver puts the attempts of a replaced record aside, so that it has new ones when its
// commit counts again, as a renewal with the fields of set. They are kept: a verdict of one
// of them may still come. false = the record is not replaced any more, somebody renewed it.
func (s *Store) startOver(ctx context.Context, f, set bson.D) (bool, error) {
	f = append(slices.Clone(f), bson.E{Key: "stale", Value: true}, bson.E{Key: fieldState, Value: StateRequested})
	list := func(field string) bson.D { return bson.D{{Key: "$ifNull", Value: bson.A{"$" + field, bson.A{}}}} }
	count := bson.D{{Key: "$add", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldRenewals, 0}}}, 1}}}
	res, err := s.col.UpdateOne(ctx, f, mongo.Pipeline{
		{{Key: "$set", Value: append(slices.Clone(set), bson.E{Key: fieldEarlier, Value: bson.D{{Key: "$concatArrays", Value: bson.A{list(fieldEarlier), list("attempts")}}}}, bson.E{Key: fieldRenewals, Value: count})}},
		{{Key: "$unset", Value: "attempts"}},
	})
	if err != nil {
		return false, fmt.Errorf("put the reviewers of before aside: %w", err)
	}
	return res.MatchedCount > 0, nil
}

// setRequested writes what a new request changes on the record that is there. A replaced one
// without an open reviewer is renewed by it; one with an open reviewer has its workflow.
func (s *Store) setRequested(ctx context.Context, f, set bson.D, have *Record) error {
	if a := have.Last(); have.Stale && have.State == StateRequested && (a == nil || a.Problem != "") {
		renewed, err := s.startOver(ctx, f, set)
		if err != nil {
			return err
		}
		if renewed {
			have.Earlier, have.Attempts = append(have.Earlier, have.Attempts...), nil
			have.Renewals++
			return nil
		}
	}
	if _, err := s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: set}}); err != nil {
		return fmt.Errorf("update review request: %w", err)
	}
	return nil
}
