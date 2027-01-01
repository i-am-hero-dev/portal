package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/readfirst"
)

// ReadFirst builds the text that tells an agent what to read before it works on
// a task (the readfirst package).
type ReadFirst interface {
	For(ctx context.Context, t *taskmodel.Task) (string, error)
}

// SetReadFirst turns the text on; without it runs carry none.
func (s *Runs) SetReadFirst(r ReadFirst) { s.readFirst = r }

// applyReadFirst puts the text on a run whose agent does the task. A hosted Codex
// session has no tools to read the task, so its text names none. A session in a folder
// a person chose gets only their words.
func (s *Runs) applyReadFirst(ctx context.Context, t *taskmodel.Task, r *model.Run) (err error) {
	works := r.Mode == model.ModeAuto || r.Mode == model.ModeHandsOn
	other := r.Orchestrator != nil || r.Review != nil || r.CommitReview != nil || len(r.ReviewTasks) > 0 || r.InFolder()
	if s.readFirst == nil || !works || other {
		return nil
	}
	if r.Pipeline == model.CodexPipeline {
		r.ReadFirst = readfirst.WithoutTools
		return nil
	}
	r.ReadFirst, err = s.readFirst.For(ctx, t)
	return err
}
