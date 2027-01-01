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

// PredictedWriter is the task storage's guarded write of a prediction. It is
// asked for by type assertion so the TaskWriter interface (and its mocks) stay
// as they are; the Mongo storage has it.
type PredictedWriter interface {
	ApplyPredictedIfNewer(ctx context.Context, taskID bson.ObjectID, gen string, ch *tasktier.Change) (bool, error)
	MarkPredictionStarted(ctx context.Context, taskID bson.ObjectID, gen string) (bool, error)
	TakeOverPrediction(ctx context.Context, taskID bson.ObjectID, oldGen, newGen string) (bool, error)
}

// MarkPredictionStarted makes gen the task's newest prediction run, so that
// every older run's RecordPredictedGen is refused from now on. It reports
// false when a newer run is already recorded.
func (s *Service) MarkPredictionStarted(ctx context.Context, t *model.Task, gen string) (bool, error) {
	w, ok := s.tasks.(PredictedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot mark a started prediction")
	}
	return w.MarkPredictionStarted(ctx, t.ID, gen)
}

// TakeOverPrediction moves the started-run mark from oldGen to newGen only
// while no newer prediction has started or written (see the storage method).
// It reports false when one has.
func (s *Service) TakeOverPrediction(ctx context.Context, t *model.Task, oldGen, newGen string) (bool, error) {
	w, ok := s.tasks.(PredictedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot take over a prediction")
	}
	return w.TakeOverPrediction(ctx, t.ID, oldGen, newGen)
}

// CanPredict says whether a prediction of name would be taken for t: the project has a
// confirmed repo and the set in force has the tier. It returns ErrFileNotRead while the
// repo's tier file was never read: the set in force is not known then.
func (s *Service) CanPredict(ctx context.Context, t *model.Task, name string) (bool, error) {
	view, err := s.TaskView(ctx, t)
	if err != nil {
		return false, err
	}
	if view.Effective.Applies && view.Reading {
		return false, tasktier.ErrFileNotRead
	}
	return view.Effective.Applies && slices.Contains(view.Names, name), nil
}

// RecordPredictedGen stores the guess of prediction run gen ("" clears it) and
// reports whether it did. It is called by code, never by a request: the history
// says "system". The write is conditional and atomic: it happens only while the owner has set no tier and no newer run has
// written one, so a slow run cannot overwrite or clear a newer prediction.
func (s *Service) RecordPredictedGen(ctx context.Context, t *model.Task, gen, name, reason string) (bool, error) {
	w, ok := s.tasks.(PredictedWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot write a guarded prediction")
	}
	return s.recordPredicted(ctx, t, gen, name, reason, func(ch *tasktier.Change) (bool, error) {
		return w.ApplyPredictedIfNewer(ctx, t.ID, gen, ch)
	}, false)
}

// readWriter is the storage side of a tier that the reader of a task's text gave.
type readWriter interface {
	ApplyReadPrediction(ctx context.Context, t *model.Task, gen string, ch *tasktier.Change) (bool, error)
}

// RecordReadTier is RecordPredictedGen for the reader of the text of t: it writes only
// while the task and its reading are as t has them. Repeated, it changes nothing.
func (s *Service) RecordReadTier(ctx context.Context, t *model.Task, gen, name, reason string) (bool, error) {
	w, ok := s.tasks.(readWriter)
	if !ok {
		return false, errors.New("tasktier service: the task storage cannot write the tier of a reader")
	}
	return s.recordPredicted(ctx, t, gen, name, reason, func(ch *tasktier.Change) (bool, error) {
		return w.ApplyReadPrediction(ctx, t, gen, ch)
	}, true)
}

func (s *Service) recordPredicted(ctx context.Context, t *model.Task, gen, name, reason string, apply func(*tasktier.Change) (bool, error), byReader bool) (bool, error) {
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
	applied, err := apply(ch)
	if err != nil || !applied {
		return false, err
	}
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	t.Tier.Predicted, t.Tier.PredictedGen, t.Tier.PredictedByReader = name, gen, byReader
	t.Tier.History = append(t.Tier.History, *ch)
	s.told(ctx, t.ID)
	return true, nil
}
