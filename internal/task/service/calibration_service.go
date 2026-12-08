package service

import (
	"context"
	"fmt"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var _ task.CalibrationReader = (*TaskService)(nil)

// verdictReader is the storage read of the calibration page; the Mongo
// storage has it (kept off task.Storage so its mocks stay as they are).
type verdictReader interface {
	FindWithVerdicts(ctx context.Context) ([]*model.Task, error)
}

// Calibration counts the owner's verdicts on the tenant's tasks per agent,
// evidence kind and confidence bucket (HERO-143). The sums are done in Go
// over the few tasks that have verdicts.
func (s *TaskService) Calibration(ctx context.Context) (model.Calibration, error) {
	store, ok := s.storage.(verdictReader)
	if !ok {
		return model.Calibration{}, fmt.Errorf("this storage cannot list verdicts")
	}
	tasks, err := store.FindWithVerdicts(ctx)
	if err != nil {
		return model.Calibration{}, err
	}
	return model.ComputeCalibration(tasks), nil
}
