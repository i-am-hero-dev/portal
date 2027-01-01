package probe

import (
	"context"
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

	"iamhero.dev/internal/admin"
	"iamhero.dev/internal/admin/model"
	"iamhero.dev/pkg/utc"
)

const (
	sampleSchedule = "admin-temporal-health"
	sampleActivity = "admin.sample_temporal_health"
	sampleWorkflow = "admin.temporal_health"
)

type SampleWriter interface {
	SaveTemporalSample(context.Context, model.TemporalSample) error
}

// Sample stores independently observed fields. If both probes fail, keep the
// old observation so the panel can show when data last arrived.
func Sample(ctx context.Context, p admin.Probe, writer SampleWriter) error {
	at := utc.Now()
	sample := model.TemporalSample{At: at}
	waiter, waiterErr := p.Waiter(ctx)
	if waiterErr == nil {
		sample.Waiter = waiter
	}
	failed, failedErr := p.FailedWorkflows(ctx, at.Add(-24*time.Hour))
	if failedErr == nil {
		sample.FailedWorkflows = &failed
	}
	mailFailed, mailErr := p.FailedMagicLinkMail(ctx, at.Add(-24*time.Hour))
	if mailErr == nil {
		sample.FailedMagicLinkMail = &mailFailed
	}
	if waiterErr != nil && failedErr != nil && mailErr != nil {
		return errors.Join(waiterErr, failedErr, mailErr)
	}
	return writer.SaveTemporalSample(ctx, sample)
}

func collect(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    12 * time.Second,
		ScheduleToCloseTimeout: 45 * time.Second,
		RetryPolicy:            &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	return workflow.ExecuteActivity(ctx, sampleActivity).Get(ctx, nil)
}

// RegisterSampler registers the scheduled workflow and its storage activity.
func RegisterSampler(w worker.Worker, p admin.Probe, writer SampleWriter) {
	w.RegisterWorkflowWithOptions(collect, workflow.RegisterOptions{Name: sampleWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		return Sample(ctx, p, writer)
	}, activity.RegisterOptions{Name: sampleActivity})
}

// EnsureSampler creates one schedule for the installation.
func EnsureSampler(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      sampleSchedule,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: model.TemporalSampleInterval}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       sampleSchedule,
			Workflow:                 sampleWorkflow,
			TaskQueue:                queue,
			WorkflowExecutionTimeout: time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create Temporal health schedule: %w", err)
	}
	return nil
}
