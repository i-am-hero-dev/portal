package service

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// toFile keeps the carried records that have work to do, as any pending record holds the next
// round back: a key without a destination, and a defect whose subtask is done and is reopened.
// The destination is the newest filed record; a later cancelled one does not hide it.
func (s *Results) toFile(ctx context.Context, epicID bson.ObjectID, carried []model.Filing) ([]model.Filing, error) {
	if len(carried) == 0 {
		return nil, nil
	}
	records, err := s.Store.Unsettled(ctx, epicID)
	if err != nil {
		return nil, err
	}
	filed := map[string]model.Filing{}
	for _, f := range records { // the oldest round first
		if f.State == model.FilingFiled {
			filed[f.Key] = f
		}
	}
	subs, err := s.Epics.Tasks.FindByParentID(ctx, epicID)
	if err != nil {
		return nil, fmt.Errorf("list the subtasks of the epic: %w", err)
	}
	return slices.DeleteFunc(carried, func(c model.Filing) bool {
		dest, ok := filed[c.Key]
		if !ok {
			return false
		}
		return c.Kind != model.KindDefect || !slices.ContainsFunc(subs, func(t *taskmodel.Task) bool {
			return dest.TaskID != nil && t.ID == *dest.TaskID && t.DeletedAt == nil && t.Status == taskmodel.StatusDone
		})
	}), nil
}
