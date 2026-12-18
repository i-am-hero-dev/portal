package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task/model"
)

// tierRowReader is the storage's streaming read for the tier calibration; the
// Mongo storage has it (kept off task.Storage so its mocks stay as they are).
type tierRowReader interface {
	EachTierRow(ctx context.Context, projectID bson.ObjectID, fn func(*model.Task) error) error
}

// EachTierRow calls fn for each task of a project, subtasks included, with
// only id, key, status and tier filled in.
func (s *TaskService) EachTierRow(ctx context.Context, projectID string, fn func(*model.Task) error) error {
	r, ok := s.storage.(tierRowReader)
	if !ok {
		all, err := s.ListAll(ctx, projectID)
		if err != nil {
			return err
		}
		for _, t := range all {
			if err = fn(t); err != nil {
				return err
			}
		}
		return nil
	}
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return project.ErrProjectNotFound
	}
	return r.EachTierRow(ctx, oid, fn)
}

// tierListReader is the storage's keyed read for the tier calibration list.
type tierListReader interface {
	FindTierListRows(ctx context.Context, projectID bson.ObjectID, keys []string) ([]*model.Task, error)
}

// TierListRows returns key, title and status of the project's tasks with the
// given keys (one page of the calibration list).
func (s *TaskService) TierListRows(ctx context.Context, projectID string, keys []string) ([]*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	if r, ok := s.storage.(tierListReader); ok {
		return r.FindTierListRows(ctx, oid, keys)
	}
	all, err := s.ListAll(ctx, projectID)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(keys))
	for _, k := range keys {
		want[k] = true
	}
	var out []*model.Task
	for _, t := range all {
		if want[t.Key] {
			out = append(out, t)
		}
	}
	return out, nil
}
