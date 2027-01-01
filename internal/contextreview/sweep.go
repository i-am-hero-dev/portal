package contextreview

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// The start from a request can be lost (the hub restarts, Temporal is down
// longer than the retries). A schedule picks up what is still unchecked, so
// no context stays on CHECKING for good.
const (
	SweepWorkflowName = "contextreview.sweep"
	sweepActivity     = "contextreview.unchecked"
	sweepPageActivity = "contextreview.unchecked_page"
	sweepScheduleID   = "contextreview-sweep"
	sweepEvery        = 10 * time.Minute
	sweepBatch        = 50
)

// SweepEntry identifies a pending description and the cursor for its page.
type SweepEntry struct {
	ID       bson.ObjectID `bson:"_id" json:"id"`
	TenantID string        `bson:"tenantID" json:"tenantID"`
	Name     string        `bson:"name" json:"name"`
}

// Unchecked is the activity used by sweep histories from before pagination.
func (r *Reviewer) Unchecked(ctx context.Context) ([]Input, error) {
	page, err := r.UncheckedPage(ctx, bson.NilObjectID)
	if err != nil {
		return nil, err
	}
	out := make([]Input, 0, len(page))
	for _, row := range page {
		out = append(out, Input{TenantID: row.TenantID, Name: row.Name})
	}
	return out, nil
}

// UncheckedPage reads pending descriptions in stable ID order so failed
// reviews on one page cannot block the following pages.
func (r *Reviewer) UncheckedPage(ctx context.Context, after bson.ObjectID) ([]SweepEntry, error) {
	filter := bson.D{
		{Key: "_id", Value: bson.D{{Key: "$gt", Value: after}}},
		{Key: "unchecked", Value: true},
		{Key: "description", Value: bson.D{{Key: "$gt", Value: ""}}},
	}
	opts := options.Find().
		SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "name", Value: 1}}).
		SetSort(bson.D{{Key: "_id", Value: 1}}).SetLimit(sweepBatch)
	cur, err := r.Contexts.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("list unchecked contexts: %w", err)
	}
	var docs []SweepEntry
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode unchecked contexts: %w", err)
	}
	return docs, nil
}

// Sweep starts a child for each unchecked context. A review already running
// with the same workflow ID keeps running while the sweep advances.
func Sweep(ctx workflow.Context, model string) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	if workflow.GetVersion(ctx, "page-unchecked-contexts", workflow.DefaultVersion, 1) == workflow.DefaultVersion {
		var list []Input
		if err := workflow.ExecuteActivity(actx, sweepActivity).Get(actx, &list); err != nil {
			return err
		}
		for _, in := range list {
			in.Model = model
			startSweepReview(ctx, in)
		}
		return nil
	}
	var after bson.ObjectID
	for {
		var page []SweepEntry
		if err := workflow.ExecuteActivity(actx, sweepPageActivity, after).Get(actx, &page); err != nil {
			return err
		}
		for _, row := range page {
			startSweepReview(ctx, Input{TenantID: row.TenantID, Name: row.Name, Model: model})
		}
		if len(page) < sweepBatch {
			return nil
		}
		after = page[len(page)-1].ID
	}
}

func startSweepReview(ctx workflow.Context, in Input) {
	cctx := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
		WorkflowID:        "context-review-" + in.TenantID + "-" + in.Name,
		ParentClosePolicy: enumspb.PARENT_CLOSE_POLICY_ABANDON,
	})
	if err := workflow.ExecuteChildWorkflow(cctx, WorkflowName, in).GetChildWorkflowExecution().Get(cctx, nil); err != nil {
		workflow.GetLogger(ctx).Info("context review not started", "context", in.Name, "error", err)
	}
}

// EnsureSweepSchedule creates the schedule once; an existing one is kept.
func EnsureSweepSchedule(ctx context.Context, c client.Client, taskQueue, model string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      sweepScheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: "contextreview-sweep-run", Workflow: SweepWorkflowName, TaskQueue: taskQueue,
			Args: []any{model}, WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create context review sweep schedule: %w", err)
	}
	return nil
}
