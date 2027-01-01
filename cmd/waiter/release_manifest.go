package main

import (
	"context"
	"errors"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner/releasestore"
	"iamhero.dev/pkg/mg"
)

const releaseManifestWorkflow = "runner.refresh_release_manifest"
const releaseManifestActivity = "runner.store_release_manifest"

func refreshReleaseManifest(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 20 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	return workflow.ExecuteActivity(ctx, releaseManifestActivity).Get(ctx, nil)
}

// releaseManifestRegistry is the part of a worker the refresh needs.
type releaseManifestRegistry interface {
	RegisterWorkflowWithOptions(w any, options workflow.RegisterOptions)
	RegisterActivityWithOptions(a any, options activity.RegisterOptions)
}

// registerReleaseManifest registers what the schedule runs: refresh stores the manifest anew.
func registerReleaseManifest(w releaseManifestRegistry, refresh func(context.Context) error) {
	w.RegisterWorkflowWithOptions(refreshReleaseManifest, workflow.RegisterOptions{Name: releaseManifestWorkflow})
	w.RegisterActivityWithOptions(refresh, activity.RegisterOptions{Name: releaseManifestActivity})
}

func wireReleaseManifest(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session) error {
	if !cfg.R2.Enabled() {
		return nil
	}
	source, err := attachment.NewR2(cfg.R2.Endpoint, cfg.R2.Bucket, cfg.R2.AccessKeyID, cfg.R2.SecretKey)
	if err != nil {
		return err
	}
	store := releasestore.New(ses)
	registerReleaseManifest(w, func(ctx context.Context) error { return store.Refresh(ctx, source) })
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	_, err = tc.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:                 "runner-release-manifest",
		Spec:               client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: time.Minute}}},
		Overlap:            enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		TriggerImmediately: true,
		Action: &client.ScheduleWorkflowAction{
			ID: "runner-release-manifest-refresh", Workflow: releaseManifestWorkflow, TaskQueue: cfg.Temporal.TaskQueue,
			WorkflowExecutionTimeout: time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if errors.As(err, &exists) || errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return nil
	}
	return err
}
