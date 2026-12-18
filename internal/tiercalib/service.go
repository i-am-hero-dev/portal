package tiercalib

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tierpredict"
)

// TaskReader streams a project's tasks (subtasks included) with the fields the
// numbers need; the task service does.
type TaskReader interface {
	EachTierRow(ctx context.Context, projectID string, fn func(*taskmodel.Task) error) error
	// TierListRows returns key, title and status of the tasks with the given keys.
	TierListRows(ctx context.Context, projectID string, keys []string) ([]*taskmodel.Task, error)
}

// Runs lists the tenant's split proposals; the prediction store does.
type Runs interface {
	ListSplitRuns(ctx context.Context) ([]*tierpredict.Run, error)
}

// Service builds the report of a project.
type Service struct {
	Tasks  TaskReader
	Runs   Runs
	Labels Labels // optional: the labelled sample, nil until it exists
}

// Report streams the project's tasks once and returns the numbers. want, when
// not nil, is the group whose task keys are returned in Report.Wanted.
func (s *Service) Report(ctx context.Context, projectID string, want *Group) (Report, error) {
	runs, err := s.Runs.ListSplitRuns(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("list split proposals: %w", err)
	}
	var labels []Label
	if s.Labels != nil {
		oid, perr := bson.ObjectIDFromHex(projectID)
		if perr != nil {
			return Report{}, fmt.Errorf("project id: %w", perr)
		}
		if labels, err = s.Labels.ForProject(ctx, oid); err != nil {
			return Report{}, fmt.Errorf("read labels: %w", err)
		}
	}
	acc := NewAccumulator(runs, labels, want)
	err = s.Tasks.EachTierRow(ctx, projectID, func(t *taskmodel.Task) error {
		acc.Add(t)
		return nil
	})
	if err != nil {
		return Report{}, fmt.Errorf("read tasks: %w", err)
	}
	return acc.Report(), nil
}

// Rows returns key, title and status of the tasks with the given keys, in the
// order of keys; a key without a live task is left out.
func (s *Service) Rows(ctx context.Context, projectID string, keys []string) ([]*taskmodel.Task, error) {
	got, err := s.Tasks.TierListRows(ctx, projectID, keys)
	if err != nil {
		return nil, fmt.Errorf("read tasks of the list: %w", err)
	}
	byKey := make(map[string]*taskmodel.Task, len(got))
	for _, t := range got {
		byKey[t.Key] = t
	}
	out := make([]*taskmodel.Task, 0, len(got))
	for _, k := range keys {
		if t, ok := byKey[k]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}
