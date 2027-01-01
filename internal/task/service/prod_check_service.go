package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// prodCheckStartTimeout bounds the Temporal submission RPC.
const prodCheckStartTimeout = 2 * time.Second

// SetProdChecks wires the starter of @prod checks (the hub, with Temporal).
// Without it the checks are off: on demand says so, review starts none.
func (s *TaskService) SetProdChecks(p task.ProdCheckStarter) { s.prodChecks = p }

// RunProdChecks queues the task's @prod checks
// (the "run checks" button and MCP run_prod_checks).
func (s *TaskService) RunProdChecks(ctx context.Context, taskID string) (runID string, err error) {
	if s.prodChecks == nil {
		return "", errx.Conflict("prod checks are off: the hub has no Temporal")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return "", task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return "", err
	}
	if len(t.ProdScenarios()) == 0 {
		return "", errx.Validation("this task has no @prod scenario to check")
	}
	wctx, cancel := context.WithTimeout(ctx, prodCheckStartTimeout)
	defer cancel()
	return s.prodChecks.Start(wctx, tenant.MustGet(ctx), t.ID.Hex())
}

// startProdChecksOnReview starts the checks when a task with @prod
// scenarios moves to review; it does not wait, and a failure to start is
// logged, never a failed status change. The work of a task with a pull request is
// not on production then: ProdChecksLive starts its checks.
func (s *TaskService) startProdChecksOnReview(ctx context.Context, t *model.Task, oldStatus string) {
	if s.prodChecks == nil || t.WorkStatus() != model.StatusReview || oldStatus == model.StatusReview || len(t.ProdScenarios()) == 0 {
		return
	}
	if s.pulls != nil {
		waits, err := s.pulls.AwaitsDeploy(ctx, t.ID)
		if err != nil {
			logctx.L(ctx, s.log).Warn("prod checks not started on review: the pull requests are not known", zap.Error(err), zap.String("key", t.Key))
			return
		}
		if waits {
			return
		}
	}
	if _, err := s.prodChecks.Start(ctx, tenant.MustGet(ctx), t.ID.Hex()); err != nil {
		logctx.L(ctx, s.log).Warn("start prod checks on review failed", zap.Error(err), zap.String("key", t.Key))
	}
}

// ProdChecksLive starts the checks of a task in review whose merged pull requests
// are on production since then. Told again, it starts nothing that was checked after
// that time.
func (s *TaskService) ProdChecksLive(ctx context.Context, taskID bson.ObjectID, since time.Time) error {
	if s.prodChecks == nil {
		return nil
	}
	t, err := s.storage.FindByID(ctx, taskID)
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the task that went live: %w", err)
	}
	if t.WorkStatus() != model.StatusReview {
		return nil
	}
	for id := range t.ProdScenarios() {
		if c := t.ProdCheckOf(id); c == nil || c.At.Before(since) {
			if _, err = s.prodChecks.Start(ctx, tenant.MustGet(ctx), t.ID.Hex()); err != nil {
				return fmt.Errorf("start the production checks of %s: %w", t.Key, err)
			}
			return nil
		}
	}
	return nil
}
