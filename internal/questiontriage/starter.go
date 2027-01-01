package questiontriage

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/tenant"
)

// workflowTimeout ends a run that hangs; the sweep then frees its questions.
const workflowTimeout = 10 * time.Minute

// Starter starts the triage from the hub.
type Starter struct {
	tc    client.Client
	queue string
}

var _ task.QuestionTriage = (*Starter)(nil)

// NewStarter is a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// StartTriage starts one workflow for the questions of one call. Question ids
// are never reused on a task, so the first one names the run.
func (s *Starter) StartTriage(ctx context.Context, taskID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: taskID, QuestionIDs: ids}
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "questiontriage-" + taskID + "-" + ids[0], TaskQueue: s.queue, WorkflowExecutionTimeout: workflowTimeout,
	}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start question triage: %w", err)
	}
	return nil
}
