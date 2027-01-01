package automerge

import (
	"context"
	"errors"
	"fmt"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// record loads the task's delivery record, or an empty one.
func (a *Activity) record(ctx context.Context, t *taskmodel.Task) (*model.Delivery, error) {
	rec, err := a.Records.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return &model.Delivery{TaskID: t.ID, TaskKey: t.Key, ProjectID: t.ProjectID}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load delivery record: %w", err)
	}
	return rec, nil
}
