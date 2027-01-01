package tierpredict

import (
	"context"

	taskmodel "iamhero.dev/internal/task/model"
)

// The tests that use the mocks are outside the package (mocks imports it) and need these.
const (
	Attempts     = attempts
	EditWindow   = editWindow
	MaxRetries   = maxRetries
	SweepPage    = sweepPage
	SweepStarts  = sweepStarts
	NoMoreTries  = noMoreTries
	NoSingleTier = noSingleTier
	NoteChecked  = noteChecked
)

var (
	Due       = due
	RetryWait = retryWait
)

// Retry is what the sweeper calls to start a task's prediction again.
func (s *Starter) Retry(ctx context.Context, t *taskmodel.Task, tries int, input string) (bool, error) {
	return s.retry(ctx, t, tries, input)
}
