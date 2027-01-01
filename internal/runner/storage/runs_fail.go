package storage

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// FailLive implements runner.RunStorage. The silence is read in the write itself: a stop stored
// since the run was read counts, one that the owner's Stop replaced does not. An agent that ended
// well was not silent at its end; how one without an exit code ended is not known.
func (s *RunStorage) FailLive(ctx context.Context, tenantID string, id bson.ObjectID, reason string, now time.Time) (bool, error) {
	silent := bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{"$" + model.SilentField, true}}, bson.M{"$eq": bson.A{"$" + model.TimedOutField, true}},
		bson.M{"$ne": bson.A{"$exitCode", 0}},
		bson.M{"$literal": !strings.Contains(reason, model.OrchestratorSilent)}, // named once
	}}
	res, err := s.coll.UpdateOne(ctx, bson.M{"_id": id, "tenantID": tenantID, "live": true}, bson.A{bson.M{"$set": bson.M{
		fieldState: model.RunFailed, "live": false, "updatedAt": now,
		"reason": bson.M{"$cond": bson.A{silent,
			bson.M{"$literal": model.OrchestratorSilent + "; " + reason}, bson.M{"$literal": reason},
		}},
	}}})
	if err != nil {
		return false, fmt.Errorf("fail run: %w", err)
	}
	return res.MatchedCount == 1, nil
}
