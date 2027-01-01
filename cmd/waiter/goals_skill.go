package main

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assistant"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/pkg/mg"
)

const goalsSkillRefresh = "assistant.refresh_prd_skill"
const goalsSkillActivity = "assistant.store_prd_skill"
const goalsSkillSchedule = "assistant-prd-skill"

func refreshGoalsSkill(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		// 15 s, 30 s, 1 min, 2 min: GitHub's short outages pass meanwhile.
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: 15 * time.Second, MaximumInterval: 2 * time.Minute, MaximumAttempts: 5},
	})
	return workflow.ExecuteActivity(ctx, goalsSkillActivity).Get(ctx, nil)
}

// goalsSkillRegistry is the part of a worker the refresh needs.
type goalsSkillRegistry interface {
	RegisterWorkflowWithOptions(w any, options workflow.RegisterOptions)
	RegisterActivityWithOptions(a any, options activity.RegisterOptions)
}

// registerGoalsSkill registers what the schedule runs: refresh stores the files anew.
func registerGoalsSkill(w goalsSkillRegistry, refresh func(context.Context) error) {
	w.RegisterWorkflowWithOptions(refreshGoalsSkill, workflow.RegisterOptions{Name: goalsSkillRefresh})
	w.RegisterActivityWithOptions(refresh, activity.RegisterOptions{Name: goalsSkillActivity})
}

func wireGoalsSkill(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, rdb *redis.Client, log *zap.Logger) error {
	if cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" {
		return nil
	}
	installs, err := newInstallations(ses, nil, log)
	if err != nil {
		return err
	}
	app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		return err
	}
	store := assistant.NewStoredSkill(ses, "prd")
	keys, keysErr := cfg.Encrypt.Keyring()
	if keysErr != nil {
		log.Warn("GitHub token cache unavailable", zap.Error(keysErr))
	}
	source := assistant.NewGitHubSkill(app.WithTokenCache(rdb, keys, log), "i-am-hero-dev", "skill-prd", "SKILL.md", "template.md")
	registerGoalsSkill(w, func(ctx context.Context) error { return store.Refresh(ctx, source) })
	sctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	return scheduleGoalsSkill(sctx, tc.ScheduleClient(), cfg.Temporal.TaskQueue)
}

// scheduleGoalsSkill refreshes the stored skill daily and now. Creating the
// schedule runs it at once; on later starts of the waiter the schedule exists
// and is triggered, so a restart also repairs a copy that was never loaded.
func scheduleGoalsSkill(ctx context.Context, schedules client.ScheduleClient, queue string) error {
	_, err := schedules.Create(ctx, client.ScheduleOptions{
		ID:                 goalsSkillSchedule,
		Spec:               client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: 24 * time.Hour}}},
		TriggerImmediately: true,
		Overlap:            enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: "assistant-prd-skill-refresh", Workflow: goalsSkillRefresh, TaskQueue: queue,
			WorkflowExecutionTimeout: 15 * time.Minute,
		},
	})
	if err == nil || !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return err
	}
	return schedules.GetHandle(ctx, goalsSkillSchedule).Trigger(ctx, client.ScheduleTriggerOptions{Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP})
}
