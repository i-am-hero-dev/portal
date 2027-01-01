package storage

import (
	"context"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// TestsNotOver reports whether a test of the task's commits keeps its review from starting.
type TestsNotOver func(ctx context.Context, t *taskmodel.Task, awaiting []string) (bool, error)

// WithTests has CriticalOpen leave out a review that waits for its tests; nil = no tests.
func (e *Events) WithTests(notOver TestsNotOver) *Events {
	e.testsNotOver = notOver
	return e
}

// firstDoable is the first of these events of unreviewed whose step somebody can do now, nil
// when none. A review that
// waits for tests and a closing that waits for a deploy or for running checks are not such.
func (e *Events) firstDoable(ctx context.Context, b *board, left []model.Event) (*model.Event, error) {
	byKey := make(map[string]*taskmodel.Task, len(b.tasks))
	for i := range b.tasks {
		byKey[b.tasks[i].Key] = &b.tasks[i]
	}
	for i := range left {
		t := byKey[left[i].TaskKey]
		if left[i].Kind != model.EventUnreviewed {
			if left[i].DeployOnly || left[i].ChecksOnly {
				continue
			}
			return &left[i], nil
		}
		if e.testsNotOver == nil {
			return &left[i], nil
		}
		heads, err := e.awaiting(ctx, b, t)
		if err != nil {
			return nil, err
		}
		waits, err := e.testsNotOver(ctx, t, heads)
		if err != nil {
			return nil, err
		}
		if !waits {
			return &left[i], nil
		}
	}
	return nil, nil //nolint:nilnil // no step is an answer
}
