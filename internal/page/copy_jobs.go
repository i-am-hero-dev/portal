package page

import (
	"context"
	"errors"
	"fmt"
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
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const copyWorkflow = "page.publish_copy"
const copyActivity = "page.copy_bytes"
const copyResultActivity = "page.copy_result"

// refusedCopy marks an error whose message is for the person who pressed SHARE.
const refusedCopy = "CopyRefused"

// copyFailed is the reason when nothing better is known.
const copyFailed = "something went wrong; press SHARE on the task again"

type CopyInput struct {
	TenantID string
	Actor    actor.Actor
	OwnerID  string // the person who pressed SHARE; empty in a job started before this field
	Source   bson.ObjectID
	Target   bson.ObjectID
	Version  int
}

type CopyJobs interface {
	Start(context.Context, CopyInput) error
	Status(context.Context, CopyInput) (CopyState, error)
}

// CopyState is how far a copy is. Reason says why a finished copy made no
// page; it is empty when the page was made.
type CopyState struct {
	Done   bool   `json:"done"`
	Reason string `json:"reason,omitempty"`
}

type TemporalCopies struct {
	Client  client.Client
	Queue   string
	Results settingscheck.Results
}

func (s *Service) WithCopyJobs(c CopyJobs) { s.copyJobs = c }

func copyID(in CopyInput) string {
	return "page-copy-" + in.TenantID + "-" + in.Source.Hex() + "-" + in.Target.Hex()
}

func (c TemporalCopies) Start(ctx context.Context, in CopyInput) error {
	_, err := c.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: copyID(in), TaskQueue: c.Queue, WorkflowExecutionTimeout: 5 * time.Minute,
	}, copyWorkflow, in)
	return err
}

// Status reads the stored result. Without one it asks Temporal whether the
// copy still runs: a copy that ran out of time stores nothing.
func (c TemporalCopies) Status(ctx context.Context, in CopyInput) (CopyState, error) {
	var state CopyState
	found, err := c.Results.Load(ctx, copyID(in), &state)
	if err != nil || found {
		return state, err
	}
	desc, err := c.Client.DescribeWorkflow(ctx, copyID(in), "")
	var missing *serviceerror.NotFound
	if errors.As(err, &missing) {
		return CopyState{Done: true, Reason: copyFailed}, nil
	}
	if err != nil {
		return CopyState{}, fmt.Errorf("read page copy status: %w", err)
	}
	switch desc.RawResponse.GetWorkflowExecutionInfo().GetStatus() {
	case enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING:
		return CopyState{}, nil
	case enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED:
		return CopyState{Done: true}, nil
	default:
		return CopyState{Done: true, Reason: copyFailed}, nil
	}
}

func runCopy(ctx workflow.Context, in CopyInput) error {
	copyCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	copyErr := workflow.ExecuteActivity(copyCtx, copyActivity, in).Get(copyCtx, nil)
	state := CopyState{Done: true}
	if copyErr != nil {
		state.Reason = copyFailed
		var app *temporal.ApplicationError
		if errors.As(copyErr, &app) && app.Type() == refusedCopy {
			state.Reason = app.Message()
		}
	}
	resultCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5},
	})
	resultErr := workflow.ExecuteActivity(resultCtx, copyResultActivity, in, state).Get(resultCtx, nil)
	return errors.Join(copyErr, resultErr)
}

// RegisterCopyJobs makes the copies on the waiter.
func RegisterCopyJobs(w worker.Worker, s *Service, results settingscheck.Results, pub event.Publisher) {
	w.RegisterWorkflowWithOptions(runCopy, workflow.RegisterOptions{Name: copyWorkflow})
	w.RegisterActivityWithOptions(s.copyObject, activity.RegisterOptions{Name: copyActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in CopyInput, state CopyState) error {
		return finishCopy(ctx, in, state, results, pub)
	}, activity.RegisterOptions{Name: copyResultActivity})
}

// finishCopy stores the outcome and wakes the page that waits for it.
func finishCopy(ctx context.Context, in CopyInput, state CopyState, results settingscheck.Results, pub event.Publisher) error {
	if err := results.Save(ctx, copyID(in), state); err != nil {
		return err
	}
	evt, err := eventmodel.NewEvent(live.SettingsTestReadyTopic, in.TenantID, "page", map[string]string{"key": in.Target.Hex()})
	if err != nil {
		return fmt.Errorf("encode page copy result: %w", err)
	}
	if err = pub.Publish(tenant.Set(ctx, in.TenantID), evt); err != nil {
		return fmt.Errorf("publish page copy result: %w", err)
	}
	return nil
}

func (s *Service) copyObject(ctx context.Context, in CopyInput) error {
	ctx = actor.WithOwner(actor.Set(tenant.Set(ctx, in.TenantID), in.Actor), in.OwnerID)
	if _, err := s.Get(ctx, in.Target.Hex()); !errors.Is(err, ErrNotFound) {
		return err
	}
	source, err := s.Get(ctx, in.Source.Hex())
	if errors.Is(err, ErrNotFound) {
		return refuseCopy("the page no longer exists")
	}
	if err != nil {
		return err
	}
	if source.Kind != KindQuestions || source.Version != in.Version {
		return refuseCopy("the page changed before it could be copied; press SHARE on the task again")
	}
	data, err := s.Bytes(ctx, source)
	if err != nil {
		return err
	}
	_, err = s.createWithID(ctx, bson.NilObjectID, "", source.Title, data, in.Target)
	// A full account or one that is switched off stays so: say it, do not retry.
	var refused *errx.Error
	if errors.As(err, &refused) && (refused.Kind() == errx.KindValidation || refused.Kind() == errx.KindForbidden) {
		return refuseCopy(refused.Error())
	}
	return err
}

func refuseCopy(reason string) error {
	return temporal.NewNonRetryableApplicationError(reason, refusedCopy, nil)
}
