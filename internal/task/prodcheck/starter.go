package prodcheck

import (
	"context"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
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

// Start starts the checks of one task. A run already going for the task is
// reused (two clicks, or a click while moving to review, check once). wait:
// block until it ends and return its counts.
func (s *Starter) Start(ctx context.Context, tenantID, taskID string, wait bool) (passed, failed int, err error) {
	var out Output
	run, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       "prod-checks-" + taskID,
		TaskQueue:                s.queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, WorkflowName, Input{TenantID: tenantID, TaskID: taskID})
	if err != nil {
		return 0, 0, fmt.Errorf("start prod checks: %w", err)
	}
	if wait {
		if gerr := run.Get(ctx, &out); gerr != nil {
			return 0, 0, fmt.Errorf("prod checks: %w", gerr)
		}
	}
	return out.Passed, out.Failed, nil
}
