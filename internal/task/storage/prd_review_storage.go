package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// SettlePRDReview ends the pending review of run gen with the verdict in to,
// in one conditional update: it writes only while the task's review is still
// that run's pending one. A late result of an older run, a review the owner
// already reversed, or a second delivery of the same one changes nothing and
// reports false. It never touches the task's status or text.
func (s *MongoStorage) SettlePRDReview(ctx context.Context, taskID bson.ObjectID, gen string, to *model.PRDReview) (bool, error) {
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "prdReview.gen", Value: gen}, {Key: "prdReview.state", Value: model.PRDReviewPending},
	})
	if err != nil {
		return false, err
	}
	// Gen stays on the verdict, so MarkPRDReviewApplied can find it.
	to.Gen = gen
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "prdReview", Value: to}}}})
	if err != nil {
		return false, fmt.Errorf("settle PRD review: %w", err)
	}
	return res.MatchedCount > 0, nil
}

// MarkPRDReviewApplied records that everything the verdict of run gen asks for
// is done. A review the owner changed since is left alone.
func (s *MongoStorage) MarkPRDReviewApplied(ctx context.Context, taskID bson.ObjectID, gen string) error {
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "prdReview.gen", Value: gen},
	})
	if err != nil {
		return err
	}
	if _, err = s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "prdReview.applied", Value: true}}}}); err != nil {
		return fmt.Errorf("mark PRD review applied: %w", err)
	}
	return nil
}

// SwapPRDReview replaces the review of run gen with to, in one conditional
// update: it writes only while the review is still of run gen and in one of the
// from states. It is the compare-and-set behind the owner's reversal and
// accept, which change the task only after it has won, so a verdict that
// changed in between leaves nothing half done.
func (s *MongoStorage) SwapPRDReview(ctx context.Context, taskID bson.ObjectID, gen string, from []string, to *model.PRDReview) (bool, error) {
	states := make(bson.A, len(from))
	for i, f := range from {
		states[i] = f
	}
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "prdReview.gen", Value: gen},
		{Key: "prdReview.state", Value: bson.D{{Key: "$in", Value: states}}},
	})
	if err != nil {
		return false, err
	}
	to.Gen = gen
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "prdReview", Value: to}}}})
	if err != nil {
		return false, fmt.Errorf("swap PRD review: %w", err)
	}
	return res.MatchedCount > 0, nil
}
