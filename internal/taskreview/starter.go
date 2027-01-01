package taskreview

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Starter starts the review workflow from the hub when an agent's task is
// created. It implements task.CreateHook.
type Starter struct {
	tc    client.Client
	queue string
	store Store
	log   *zap.Logger
}

// NewStarter is a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string, store Store, log *zap.Logger) *Starter {
	return &Starter{tc: tc, queue: queue, store: store, log: log}
}

// OnCreate starts the review of a task the service marked pending. A task with
// no mark (the owner's, the system's, no PRD, the review skipped) needs
// nothing. If the workflow cannot be started the task is let through at once
// rather than left locked until the deadline.
func (s *Starter) OnCreate(ctx context.Context, t *taskmodel.Task) error {
	if t.PRDReview == nil || t.PRDReview.State != taskmodel.PRDReviewPending {
		return nil
	}
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: t.ID.Hex(), Gen: t.PRDReview.Gen}
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "taskreview-" + in.TaskID + "-" + in.Gen, TaskQueue: s.queue}, WorkflowName, in)
	if err == nil {
		return nil
	}
	_, serr := s.store.SettlePRDReview(ctx, t.ID, in.Gen, &taskmodel.PRDReview{
		State: taskmodel.PRDReviewUnavailable, Reason: "the review could not be started", At: utc.Now(), Applied: true,
	})
	if serr != nil {
		logctx.L(ctx, s.log).Warn("could not release a task whose review failed to start", zap.String("task", t.Key), zap.Error(serr))
	}
	return fmt.Errorf("start task review: %w", err)
}
