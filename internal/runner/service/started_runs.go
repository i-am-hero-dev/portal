package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// StartedRuns finds the runs that scheduled messages started: such a run has
// the id of its message.
type StartedRuns struct {
	Runs interface {
		ListByIDs(ctx context.Context, ids []bson.ObjectID) ([]*model.Run, error)
	}
}

// ByMessage returns the runs of these messages by message id, each as the
// caller may see it. A message without a run is not in the map.
func (s StartedRuns) ByMessage(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*model.Run, error) {
	if len(ids) == 0 {
		return map[bson.ObjectID]*model.Run{}, nil
	}
	runs, err := s.Runs.ListByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[bson.ObjectID]*model.Run, len(runs))
	for _, r := range runs {
		out[r.ID] = r.SeenBy(caller(ctx))
	}
	return out, nil
}
