package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// prodCheckWait bounds an on-demand run: up to 20 checks of 10 s each, but
// in practice a few seconds.
const prodCheckWait = 45 * time.Second

// SetProdChecks wires the starter of @prod checks (the hub, with Temporal).
// Without it the checks are off: on demand says so, review starts none.
func (s *TaskService) SetProdChecks(p task.ProdCheckStarter) { s.prodChecks = p }

// RunProdChecks runs the task's @prod checks now and waits for the result
// (the "run checks" button and MCP run_prod_checks).
func (s *TaskService) RunProdChecks(ctx context.Context, taskID string) (passed, failed int, err error) {
	if s.prodChecks == nil {
		return 0, 0, errx.Conflict("prod checks are off: the hub has no Temporal")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return 0, 0, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return 0, 0, err
	}
	if len(t.ProdScenarios()) == 0 {
		return 0, 0, errx.Validation("this task has no @prod scenario to check")
	}
	wctx, cancel := context.WithTimeout(ctx, prodCheckWait)
	defer cancel()
	return s.prodChecks.Start(wctx, tenant.MustGet(ctx), t.ID.Hex(), true)
}

// startProdChecksOnReview starts the checks when a task with @prod
// scenarios moves to review; it does not wait, and a failure to start is
// logged, never a failed status change.
func (s *TaskService) startProdChecksOnReview(ctx context.Context, t *model.Task, oldStatus string) {
	if s.prodChecks == nil || t.Status != model.StatusReview || oldStatus == model.StatusReview || len(t.ProdScenarios()) == 0 {
		return
	}
	if _, _, err := s.prodChecks.Start(ctx, tenant.MustGet(ctx), t.ID.Hex(), false); err != nil {
		s.log.Warn("start prod checks on review failed", zap.Error(err), zap.String("key", t.Key))
	}
}
