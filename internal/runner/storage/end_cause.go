package storage

import (
	"context"
	"fmt"
	"slices"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// KeepCause implements runner.RunStorage. The cause and the reason are written in one
// update and only while there is no cause, so all who tell the end say the same one.
func (s *RunStorage) KeepCause(ctx context.Context, tenantID string, id bson.ObjectID, cause string) (string, error) {
	had := "$" + model.CauseField
	set := bson.D{
		{Key: model.CauseField, Value: bson.D{{Key: "$ifNull", Value: bson.A{had, bson.D{{Key: "$literal", Value: cause}}}}}},
		{Key: "reason", Value: bson.D{{Key: "$ifNull", Value: bson.A{had, bson.D{{Key: "$literal", Value: cause}}}}}},
	}
	var out model.Run
	err := s.coll.FindOneAndUpdate(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldReviewCommit, Value: bson.D{{Key: opExists, Value: true}}}},
		mongo.Pipeline{{{Key: "$set", Value: set}}}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&out)
	if err != nil {
		return "", fmt.Errorf("keep the cause of a review without a verdict: %w", err)
	}
	if out.CommitReview == nil {
		return "", fmt.Errorf("run %s reviews no commit", id.Hex())
	}
	return out.CommitReview.Cause, nil
}

// EndTrail are the requests of the run, how they ended and the ends of its turns.
func (s *SessionStore) EndTrail(ctx context.Context, r *model.Run) ([]model.SessionEvent, error) {
	kinds := []string{string(agent.EventApproval), string(agent.EventApprovalDone), string(agent.EventTurnEnd),
		string(agent.EventStarted), string(agent.EventAccepted)}
	filter := bson.M{"tenantID": r.TenantID, sessionRunField: r.ID, "events.kind": bson.M{"$in": kinds}, "expiresAt": bson.M{"$gt": utc.Now()}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(bson.M{"events": 1}))
	if err != nil {
		return nil, fmt.Errorf("find the end of a session: %w", err)
	}
	var batches []sessionBatch
	if err = cur.All(ctx, &batches); err != nil {
		return nil, fmt.Errorf("decode the end of a session: %w", err)
	}
	var out []model.SessionEvent
	for i := range batches {
		for _, e := range batches[i].Events {
			if slices.Contains(kinds, e.Kind) {
				out = append(out, e)
			}
		}
	}
	return out, nil
}
