package prodcheck

import (
	"context"
	"errors"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
)

// Starter starts the check workflow from the hub.
type Starter struct {
	tc    client.Client
	queue string
}

// NewStarter is a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter {
	return &Starter{tc: tc, queue: queue}
}

func workflowID(taskID string) string { return "prod-checks-" + taskID }

// Going implements Runs.
func (s *Starter) Going(ctx context.Context, taskID string) (string, error) {
	got, err := s.tc.DescribeWorkflow(ctx, workflowID(taskID), "")
	var none *serviceerror.NotFound
	if errors.As(err, &none) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("look for running prod checks: %w", err)
	}
	if got.Status != enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING {
		return "", nil
	}
	return got.WorkflowExecution.RunID, nil
}

// Begin starts the checks of one task. A run already going for the task is
// reused (two clicks, or a click while moving to review, check once): started is
// false then, and runID is that run.
func (s *Starter) Begin(ctx context.Context, tenantID, taskID string) (runID string, started bool, err error) {
	run, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                                       workflowID(taskID),
		TaskQueue:                                s.queue,
		WorkflowIDConflictPolicy:                 enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowExecutionErrorWhenAlreadyStarted: true, // else a reused run looks like a new one
	}, WorkflowName, Input{TenantID: tenantID, TaskID: taskID})
	var going *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &going) {
		return going.RunId, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("start prod checks: %w", err)
	}
	return run.GetRunID(), true, nil
}
