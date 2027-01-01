package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// noReview keeps the time of reviews out of a read of the intervals.
var noReview = bson.E{Key: "review", Value: bson.D{{Key: "$ne", Value: true}}}

// toTheEnd is for the last step of a write whose first step is stored: it runs
// also when the request is cancelled in between, and for 10 seconds at most.
func toTheEnd(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// AddReviewInterval records a review that is over, with its whole time: which
// part of it is paid for is worked out when the spend is read (model.PaidOnce).
func (s *MongoStorage) AddReviewInterval(ctx context.Context, sessionID string, b model.Binding, from, to time.Time) error {
	if err := s.refuseTaken(ctx, sessionID); err != nil {
		return err
	}
	iv := model.Interval{ID: bson.NewObjectID(), TenantID: tenant.MustGet(ctx), SessionID: sessionID, TaskID: b.TaskID, TaskKey: b.TaskKey, From: from, To: &to, Review: true}
	if _, err := s.intervals.InsertOne(ctx, &iv); err != nil {
		return fmt.Errorf("add review interval: %w", err)
	}
	// The usage of a session without a task expires; this one is part of a spend.
	// Its hours are summed again when it was written: the last answers may have
	// come before the verdict, so that no upload follows it.
	ctx, cancel := toTheEnd(ctx)
	defer cancel()
	keep := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "turnTimes.0", Value: bson.D{{Key: opExists, Value: false}}}})
	if _, err := s.transcripts.UpdateOne(ctx, keep, bson.D{
		{Key: "$unset", Value: bson.D{{Key: fieldExpireAt, Value: ""}}}, {Key: "$set", Value: bson.D{{Key: "updatedAt", Value: utc.Now()}}},
	}); err != nil {
		return fmt.Errorf("keep the usage of a reviewer: %w", err)
	}
	return nil
}

// SpendIntervals returns the time that each of the tasks pays for, reviews
// included. It is cut by what else its session did, on any task, so the other
// intervals of those sessions are read too.
func (s *MongoStorage) SpendIntervals(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Interval, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	var sessions []string
	of := mg.MustWithTenant(ctx, bson.D{{Key: fieldTaskID, Value: bson.D{{Key: "$in", Value: taskIDs}}}})
	if err := s.intervals.Distinct(ctx, fieldSessionID, of).Decode(&sessions); err != nil {
		return nil, fmt.Errorf("find the sessions of the tasks: %w", err)
	}
	if len(sessions) == 0 {
		return nil, nil
	}
	// One read holds all that each session did, so a claim made in between changes nothing.
	all, err := s.findAllIntervals(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: sessions}}}})
	if err != nil {
		return nil, err
	}
	asked := make(map[bson.ObjectID]bool, len(taskIDs))
	for _, id := range taskIDs {
		asked[id] = true
	}
	return slices.DeleteFunc(model.PaidOnce(all), func(iv model.Interval) bool { return !asked[iv.TaskID] }), nil
}

// Reviewed reports whether the session has reviewed a task.
func (s *MongoStorage) Reviewed(ctx context.Context, sessionID string) (bool, error) {
	n, err := s.intervals.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSessionID, Value: sessionID}, {Key: "review", Value: true},
	}), options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("count the reviews of a session: %w", err)
	}
	return n > 0, nil
}
