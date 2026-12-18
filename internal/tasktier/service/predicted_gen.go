package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// predictedWriter is the task storage's guarded write of a prediction. It is
// asked for by type assertion so the TaskWriter interface (and its mocks) stay
// as they are; the Mongo storage has it.
type predictedWriter interface {
	ApplyPredictedIfNewer(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change) (bool, error)
	MarkPredictionStarted(ctx context.Context, taskID bson.ObjectID, gen string) (bool, error)
}

// MarkPredictionStarted makes gen the task's newest prediction run, so that
// every older run's RecordPredictedGen is refused from now on. It reports
// false when a newer run is already recorded.
func (s *Service) MarkPredictionStarted(ctx context.Context, t *model.Task, gen string) (bool, error) {
	w, ok := s.tasks.(predictedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot mark a started prediction")
	}
	return w.MarkPredictionStarted(ctx, t.ID, gen)
}

// RecordPredictedGen stores the guess of prediction run gen ("" clears it) and
// reports whether it did. Unlike RecordPredicted the write is conditional and
// atomic: it happens only while the owner has set no tier and no newer run has
// written one, so a slow run cannot overwrite or clear a newer prediction.
func (s *Service) RecordPredictedGen(ctx context.Context, t *model.Task, gen, name, reason string) (bool, error) {
	w, ok := s.tasks.(predictedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot write a guarded prediction")
	}
	view, err := s.TaskView(ctx, t)
	if err != nil {
		return false, err
	}
	if !view.Effective.Applies {
		return false, errx.Validation("this project has no confirmed repo, so its tasks have no tier")
	}
	if name != "" && !slices.Contains(view.Names, name) {
		return false, errx.Validation(fmt.Sprintf("tier %q is not in the set in force", name))
	}
	ch := &tasktier.Change{
		Kind: tasktier.KindPredicted, By: tasktier.BySystem, Reason: reason,
		At: utc.Now(), Source: view.Source, Version: view.Version,
	}
	if name != "" {
		ch.Names = []string{name}
	}
	applied, err := w.ApplyPredictedIfNewer(ctx, t.ID, gen, ch)
	if err != nil || !applied {
		return false, err
	}
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	t.Tier.Predicted, t.Tier.PredictedGen = name, gen
	t.Tier.History = append(t.Tier.History, *ch)
	return true, nil
}
