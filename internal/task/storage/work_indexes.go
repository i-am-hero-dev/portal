package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// ensureWorkIndexes creates the indexes of the agent work reads. Only the
// tasks that have the field are in each index (a partial filter), so they
// stay small next to the whole collection.
func (s *MongoStorage) ensureWorkIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		// "My claimed tasks" and "free the claims of an ended run".
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldClaimActor, Value: 1}, {Key: "claim.expiresAt", Value: 1}},
			Options: options.Index().
				SetPartialFilterExpression(bson.D{{Key: fieldClaimActor, Value: bson.D{{Key: opExists, Value: true}}}}),
		},
		// "Work in flight": tasks handed to a session, under review, claimed.
		handoffIndex(fieldClaimExpires),
		handoffIndex(fieldAssignmentExpires),
		handoffIndex(fieldLastEndAt),
		handoffIndex(fieldReviewHoldExpires),
		handoffIndex(fieldStartedReviewID), // which reviews are over
		// The claims that wait, and the released ones that are not dealt with, of all
		// tenants: a handful at any time, looked for every few minutes.
		{Keys: bson.D{{Key: fieldClaimWaitsAt, Value: 1}}, Options: options.Index().SetSparse(true)},
		{Keys: bson.D{{Key: fieldWaitReleaseID, Value: 1}}, Options: options.Index().SetSparse(true)},
		// The scheduler's candidates: open repeating tasks, in defer order.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "status", Value: 1}, {Key: "deferUntil", Value: 1}},
			Options: options.Index().
				SetPartialFilterExpression(bson.D{{Key: "repeat", Value: bson.D{{Key: opExists, Value: true}}}}),
		},
		// Check tasks that wait for a date (see DeferredChecks).
		{
			Keys: bson.D{{Key: deferUntilField, Value: 1}},
			Options: options.Index().SetName("deferred_checks").
				SetPartialFilterExpression(bson.D{{Key: linkKindField, Value: model.LinkChecks}}),
		},
		// The questions being sorted, a handful at any time: the sweep that
		// frees a stuck one reads no other task.
		{
			Keys: bson.D{{Key: fieldTriageState, Value: 1}},
			Options: options.Index().SetName("questions_in_triage").
				SetPartialFilterExpression(bson.D{{Key: fieldTriageState, Value: model.TriagePending}}),
		},
		// The tasks with a question sent back to its agent, for the owner's
		// filtered list.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "updatedAt", Value: -1}, {Key: "_id", Value: -1}},
			Options: options.Index().SetName("returned_questions").
				SetPartialFilterExpression(bson.D{{Key: fieldTriageState, Value: model.TriageReturned}}),
		},
		// The tasks with an open question, most recently changed first: the
		// nav badge and the questions list never read the other tasks.
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "updatedAt", Value: -1}, {Key: "_id", Value: -1}},
			Options: options.Index().SetName("open_questions").
				SetPartialFilterExpression(bson.D{{Key: fieldOpenQuestions, Value: bson.D{{Key: "$gt", Value: 0}}}}),
		},
	})
	if err != nil {
		return fmt.Errorf("ensure task work indexes: %w", err)
	}
	return nil
}

// handoffIndex holds only the tasks that have the record whose expiry is field.
func handoffIndex(field string) mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: field, Value: 1}},
		Options: options.Index().
			SetPartialFilterExpression(bson.D{{Key: field, Value: bson.D{{Key: opExists, Value: true}}}}),
	}
}
