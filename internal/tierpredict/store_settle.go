package tierpredict

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// fieldState is the run document's state field, named once so the many
// filters on it do not repeat the literal.
const fieldState = "state"

// ListProposed returns the proposed runs of every tenant, whole. It is the one
// read here that spans tenants, on purpose: the settling pass cleans up after
// a change of behaviour that concerns all of them, and takes each run's own
// tenant from the run. Do not call it from request handling.
func (s *MongoStore) ListProposed(ctx context.Context) ([]*Run, error) {
	cur, err := s.col.Find(ctx, bson.D{{Key: fieldState, Value: StateProposed}})
	if err != nil {
		return nil, fmt.Errorf("list proposed tier predictions: %w", err)
	}
	var out []*Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode proposed tier predictions: %w", err)
	}
	return out, nil
}

// ListSettledUnwritten returns the applied runs of every tenant that have
// parts and no note: candidates for a run the first version of the settling
// pass marked applied although the guarded write stored nothing. The model is
// NOT a condition: the proposal came from the predictor, so on prod those runs
// carry its model. Whether the tier really is missing is read from the task
// (see Settler.stuck); a run checked once gets a note, so a later pass does not
// list it again.
func (s *MongoStore) ListSettledUnwritten(ctx context.Context) ([]*Run, error) {
	cur, err := s.col.Find(ctx, bson.D{
		{Key: fieldState, Value: StateApplied},
		{Key: "parts.0", Value: bson.D{{Key: "$exists", Value: true}}},
		{Key: "note", Value: nil},
	})
	if err != nil {
		return nil, fmt.Errorf("list settled tier predictions: %w", err)
	}
	var out []*Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode settled tier predictions: %w", err)
	}
	return out, nil
}
