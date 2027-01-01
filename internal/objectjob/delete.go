// Package objectjob schedules deletions of immutable objects on the waiter.
package objectjob

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const deleteWorkflow = "objects.delete"
const deleteActivity = "objects.delete_one"

type Deleter struct {
	Client client.Client
	Queue  string
}

func (d Deleter) Delete(ctx context.Context, key string) error {
	if d.Client == nil {
		return errors.New("object deletions require Temporal")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	id := fmt.Sprintf("objects-delete-%x", sha256.Sum256([]byte(key)))
	_, err := d.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: id, TaskQueue: d.Queue,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE_FAILED_ONLY,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		WorkflowExecutionTimeout: time.Hour,
	}, deleteWorkflow, key)
	var duplicate *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &duplicate) {
		return nil
	}
	return err
}

func remove(ctx workflow.Context, key string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 8, MaximumInterval: 5 * time.Minute},
	})
	return workflow.ExecuteActivity(ctx, deleteActivity, key).Get(ctx, nil)
}

func RegisterDeletes(w worker.Worker, deleteObject func(context.Context, string) error) {
	w.RegisterWorkflowWithOptions(remove, workflow.RegisterOptions{Name: deleteWorkflow})
	w.RegisterActivityWithOptions(deleteObject, activity.RegisterOptions{Name: deleteActivity})
}
