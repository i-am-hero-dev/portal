package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// SeedWriter is the storage side of the seed and of the run that must not replace it; the
// Mongo storage has it.
type SeedWriter interface {
	ApplySeed(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change) (bool, error)
	MarkCreationStarted(ctx context.Context, taskID bson.ObjectID, gen string) (bool, error)
}

// RecordSeed stores name as the seed of a finding's task, as a run of its own, and reports
// whether it did. A refused write takes no generation.
func (s *Service) RecordSeed(ctx context.Context, t *model.Task, name string) (bool, error) {
	w, ok := s.tasks.(SeedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot write a seed")
	}
	gen := bson.NewObjectID().Hex()
	return s.recordPredicted(ctx, t, gen, name, tasktier.SeedReason, func(ch *tasktier.Change) (bool, error) {
		return w.ApplySeed(ctx, t.ID, gen, ch)
	}, false)
}

// MarkCreationStarted is MarkPredictionStarted for the run of a new task: false also when
// the task has its seed already.
func (s *Service) MarkCreationStarted(ctx context.Context, t *model.Task, gen string) (bool, error) {
	w, ok := s.tasks.(SeedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot mark the run of a new task")
	}
	return w.MarkCreationStarted(ctx, t.ID, gen)
}
