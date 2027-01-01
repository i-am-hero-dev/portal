// Package main — tierpredict.go registers the tier prediction: the workflow
// that predicts a new task's tier, off unless TIER_PREDICT_ENABLED is set and
// an LLM key is configured, the sweep that tries again for tasks left without a
// predicted tier, and the one that settles old split proposals.
package main

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// wireTierPredict registers the tier prediction workflows. The settling of
// old split proposals is registered and started whatever the prediction
// switch says: it needs no model, and the questions it closes are on the
// owner's list even when prediction is off. The predictor is
// registered only with TIER_PREDICT_ENABLED and an LLM key; the result is
// the LLM client's close func.
func wireTierPredict(w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) (func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()
	// The same set the hub resolves, from the same stored reads.
	tiers, err := tierwire.Build(ctx, ses, cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != "", log)
	if err != nil {
		return nil, fmt.Errorf("tier prediction tier service: %w", err)
	}
	if mergesPRs(cfg) { // only there is the workflow registered
		tiers.OnChanged((&tierlabel.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}).Told(log.Named("tierlabel")))
	}
	// A task service of its own: it reads the task to predict, and closing an old
	// split offer gets the same history, events and live updates as any change.
	tasks, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: taskStorage},
		Storage:  taskStorage, ProjectStorage: projStorage, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("tier prediction task service: %w", err)
	}
	store := tierpredict.NewMongoStore(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	tierpredict.RegisterSettle(w, &tierpredict.Settler{Tiers: tiers, Tasks: tasks, Store: store, Log: log.Named("tierpredict")})
	// Once per boot: split questions asked before the owner stopped being asked
	// take the strictest tier and leave the Decisions list. Nothing is left to
	// do on later boots, so the repeat is one empty query.
	if run, serr := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "tierpredict-settle-" + utc.Now().Format("20060102150405"), TaskQueue: cfg.Temporal.TaskQueue}, tierpredict.SettleWorkflow); serr != nil {
		log.Warn("could not start the settling of split proposals", zap.Error(serr))
	} else {
		log.Info("split proposal settling started", zap.String("workflow_id", run.GetID()), zap.String("run_id", run.GetRunID()), zap.String("task_queue", cfg.Temporal.TaskQueue))
	}
	sweeper := &tierpredict.Sweeper{Tasks: taskStorage, Store: store, Log: log.Named("tierpredict")}
	tierpredict.RegisterSweep(w, sweeper) // it does nothing until it has a Starter
	if !cfg.LLM.TierPredict {
		log.Info("tier prediction off: TIER_PREDICT_ENABLED is not set")
		return func() {}, nil
	}
	llmClient := buildWaiterLLMClient(cfg.LLM, log)
	if llmClient == nil {
		log.Info("tier prediction off: no LLM key")
		return func() {}, nil
	}
	tierpredict.Register(w,
		&tierpredict.Predictor{Tiers: tiers, Tasks: tasks, Store: store, LLM: llmClient, Log: log.Named("tierpredict")},
	)
	sweeper.Starter = tierStarter(tc, cfg, ses, tiers, log)
	if err = tierpredict.EnsureSweepSchedule(ctx, tc, cfg.Temporal.TaskQueue); err != nil {
		return nil, err
	}
	log.Info("tier prediction registered", zap.String("model", tierpredict.Model))
	return func() {
		if cerr := llmClient.Close(); cerr != nil {
			log.Debug("close tier prediction LLM client", zap.Error(cerr))
		}
	}, nil
}

// predictsTiers says whether this waiter runs the predictions, see wireTierPredict.
func predictsTiers(cfg config.LLMConfig) bool {
	return cfg.TierPredict && (cfg.AnthropicKey != "" || cfg.OpenAIKey != "")
}

// usualPrediction is what predicts the tier of a new task: nil where this waiter runs none.
func usualPrediction(cfg config.LLMConfig, starter func() task.CreateHook) task.CreateHook {
	if !predictsTiers(cfg) {
		return nil
	}
	return starter()
}

// tierStarter starts the prediction of a task's tier.
func tierStarter(tc client.Client, cfg *config.Config, ses *mg.Session, tiers *tiersvc.Service, log *zap.Logger) *tierpredict.Starter {
	return tierpredict.NewStarter(tc, cfg.Temporal.TaskQueue, tiers, tierpredict.NewMongoStore(ses), log.Named("tierpredict")).WithRepoReason(tierwire.WhyNoRepo(ses))
}
