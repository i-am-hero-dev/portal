package reaction

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// KeepRequest stores text as the request of the attempt of runID while it has none, and
// returns what the attempt has then: a repeated send is recognised by its text. It is
// ErrNotWaiting when the review or the attempt is over, so nothing is sent for it.
func (s *Store) KeepRequest(ctx context.Context, id, runID bson.ObjectID, text string) (string, error) {
	unset := bson.D{{Key: "$exists", Value: false}}
	none := bson.D{{Key: "runID", Value: runID}, {Key: "request", Value: unset}, {Key: "problem", Value: unset}, {Key: fieldCancelled, Value: bson.D{{Key: "$ne", Value: true}}}}
	f, err := scoped(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: StateRequested}, current(),
		{Key: "attempts", Value: bson.D{{Key: "$elemMatch", Value: none}}}})
	if err != nil {
		return "", err
	}
	if _, err = s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: bson.D{{Key: "attempts.$.request", Value: text}}}}); err != nil {
		return "", fmt.Errorf("keep the request of an attempt: %w", err)
	}
	if f, err = scoped(ctx, bson.D{{Key: "_id", Value: id}}); err != nil {
		return "", err
	}
	var r Record
	if err = s.col.FindOne(ctx, f, options.FindOne().SetProjection(bson.D{{Key: "attempts", Value: 1}, {Key: fieldState, Value: 1}, {Key: "stale", Value: 1}})).Decode(&r); err != nil {
		return "", fmt.Errorf("read the request of an attempt: %w", err)
	}
	for i := range r.Attempts {
		if a := &r.Attempts[i]; r.State == StateRequested && !r.Stale && a.RunID == runID && a.Problem == "" && !a.Cancelled && a.Request != "" {
			return a.Request, nil
		}
	}
	return "", ErrNotWaiting // it ended, or the record started over meanwhile
}
