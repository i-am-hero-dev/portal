// Package holdtimer ends a hold at its date: nothing is written then, so no
// other event would tell that the task no longer waits.
package holdtimer

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/utc"
)

const (
	// Topic is the event of a hold whose date has come; the hub settles the task.
	Topic = "task.hold.due"

	workflowName = "task.hold.end"
	activityName = "task.hold.announce"
	// startTime bounds how long a change of a task waits for its timer.
	startTime = 2 * time.Second
)

// Input names the task.
type Input struct {
	TenantID string `json:"tenant_id"`
	TaskID   string `json:"task_id"`
}

var _ task.HoldTimer = (*Starter)(nil)

// Starter starts the timers from the hub.
type Starter struct {
	TC    client.Client
	Queue string
}

// HoldEnds starts one delayed workflow per task and date. One of a hold that was
// lifted or moved is left alone: it only makes the hub look at the task.
func (s *Starter) HoldEnds(ctx context.Context, tenantID string, taskID bson.ObjectID, at time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	_, err := s.TC.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       "hold-end-" + taskID.Hex() + "-" + strconv.FormatInt(at.Unix(), 10),
		TaskQueue:                s.Queue,
		StartDelay:               max(0, at.Sub(utc.Now())) + time.Second, // the hold stands until at
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, workflowName, Input{TenantID: tenantID, TaskID: taskID.Hex()})
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if err != nil && !errors.As(err, &started) {
		return fmt.Errorf("start the hold timer: %w", err)
	}
	return nil
}

// Workflow announces the end of the hold.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute},
	})
	return workflow.ExecuteActivity(ctx, activityName, in).Get(ctx, nil)
}

// Activities publishes the event from the waiter.
type Activities struct {
	Publisher event.Publisher
}

// Announce publishes the event.
func (a *Activities) Announce(ctx context.Context, in Input) error {
	evt, err := eventmodel.NewEvent(Topic, in.TenantID, "hold-timer", map[string]string{"taskID": in.TaskID})
	if err != nil {
		return fmt.Errorf("make the event of a hold that ends: %w", err)
	}
	return a.Publisher.Publish(ctx, evt)
}

// Register adds the workflow and its activity to the waiter.
func Register(w worker.Registry, pub event.Publisher) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: workflowName})
	w.RegisterActivityWithOptions((&Activities{Publisher: pub}).Announce, activity.RegisterOptions{Name: activityName})
}
