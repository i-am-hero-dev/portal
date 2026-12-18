// Package main is the entry point for the waiter (Temporal worker).
//
// The waiter runs background work that must survive hub restarts: agent
// planning (LLM breaks a task into subtasks) and the daily stale-task scan.
// Later phases add reminders and repeating tasks here.
package main

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/prodcheck"

	agentworkflows "iamhero.dev/internal/agent/temporal/workflows"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/temporalzap"
	"iamhero.dev/pkg/utc"
)

func main() {
	utc.MustSetUTC()

	// Bootstrap logger for config loading errors. Replaced with an
	// environment-aware logger once config is loaded.
	bootLog := zap.Must(zap.NewDevelopment())

	cfg, err := config.Load()
	if err != nil {
		bootLog.Fatal("failed to load config", zap.Error(err)) //nolint:gocritic // log.Fatal syncs internally before exit
	}

	// Environment-aware logger: production in production/staging, development otherwise.
	log := buildLogger(cfg.App.Env)
	defer func() { _ = log.Sync() }()

	ctx := context.Background()

	mongoSession := mg.NewSessionBuilder(cfg.Mongo.URI, cfg.Mongo.Database).
		WithAppName("iamhero-waiter").
		WithLogger(log)
	if connectErr := mongoSession.Connect(ctx); connectErr != nil {
		log.Fatal("failed to connect to mongodb", zap.Error(connectErr)) //nolint:gocritic // log.Fatal syncs internally before exit
	}
	defer func() {
		// Bounded disconnect so a hung MongoDB cannot block worker shutdown.
		dctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if dErr := mongoSession.Client().Disconnect(dctx); dErr != nil {
			log.Error("failed to disconnect mongodb", zap.Error(dErr))
		}
	}()

	rdbOpts, err := redis.ParseURL(cfg.Redis.URI)
	if err != nil {
		log.Fatal("failed to parse redis URI", zap.Error(err))
	}
	rdb := redis.NewClient(rdbOpts)
	defer func() {
		if closeErr := rdb.Close(); closeErr != nil {
			log.Error("failed to close redis client", zap.Error(closeErr))
		}
	}()

	publisher, err := event.NewWatermillPublisher(rdb, log)
	if err != nil {
		log.Fatal("failed to create watermill publisher", zap.Error(err))
	}
	defer publisher.Close()

	// Task and project storage — shared by planning and stale detection.
	taskStorage := taskstore.NewMongoStorage(mongoSession, log)
	projStorage := projectstore.NewMongoStorage(mongoSession, log)

	c, err := client.Dial(client.Options{
		HostPort:  cfg.Temporal.Host,
		Namespace: cfg.Temporal.Namespace,
		Logger:    temporalzap.New(log),
	})
	if err != nil {
		log.Fatal("failed to connect to Temporal", zap.Error(err))
	}
	defer c.Close()

	w := worker.New(c, cfg.Temporal.TaskQueue, worker.Options{})

	(&agentworkflows.PlanningWorkflow{}).Register(w)
	planCleanup, planErr := wirePlanningActivities(ctx, w, cfg, mongoSession, taskStorage, projStorage, publisher, log)
	if planErr != nil {
		log.Fatal("failed to wire planning activities", zap.Error(planErr))
	}
	defer planCleanup()

	// Reminders — delivered by email (via the hub's email event handler) or webhook.
	if remErr := wireReminderWorker(w, cfg, mongoSession, taskStorage, publisher, log); remErr != nil {
		log.Fatal("failed to wire reminders", zap.Error(remErr))
	}
	prodcheck.Register(w, taskStorage, publisher, prodcheck.New()) // @prod scenario checks (HERO-145)
	if snErr := wireSignupNotice(ctx, w, cfg, mongoSession, publisher, log); snErr != nil {
		log.Fatal("failed to wire the new user notice", zap.Error(snErr))
	}
	if anErr := wireAssignNotify(ctx, w, cfg, mongoSession, log); anErr != nil {
		log.Fatal("failed to wire assignee notices", zap.Error(anErr))
	}
	if lwErr := wireLimitWarn(ctx, w, c, cfg, mongoSession, log); lwErr != nil {
		log.Fatal("failed to wire limit warnings", zap.Error(lwErr))
	}
	// Auto-merge of agent PRs (HERO-171); off without the GitHub App key.
	if amErr := wireAutoMerge(w, c, cfg, mongoSession, taskStorage, projStorage, publisher, log); amErr != nil {
		log.Fatal("failed to wire auto-merge", zap.Error(amErr))
	}
	claims, claimErr := newRunClaimReleaser(mongoSession, taskStorage, projStorage, publisher, log)
	if claimErr != nil {
		log.Fatal("run claim releaser", zap.Error(claimErr))
	}
	stopRuns, runErr := startRunWorker(ctx, cfg, mongoSession, publisher, claims, log)
	if runErr != nil {
		log.Fatal("failed to start run worker", zap.Error(runErr))
	}
	defer stopRuns()

	// Stale detection — daily cron to detect inactive tasks across all projects.
	if staleErr := wireStaleDetection(ctx, w, c, cfg.Temporal.TaskQueue, mongoSession, taskStorage, projStorage, publisher, log); staleErr != nil {
		log.Fatal("failed to wire stale detection", zap.Error(staleErr))
	}

	// The shared demo is rebuilt from the seed every hour (HERO-259).
	if demoErr := wireDemoReset(w, c, cfg, mongoSession, log); demoErr != nil {
		log.Fatal("failed to wire demo reset", zap.Error(demoErr))
	}

	// Task embedding for semantic search: Store on this queue, CPU embed worker.
	stopEmbed, embedErr := wireEmbeddings(w, c, cfg, mongoSession, log)
	if embedErr != nil {
		log.Fatal("failed to wire embeddings", zap.Error(embedErr))
	}
	defer stopEmbed()

	// Inbox triage: a suggestion for every new inbox item (HERO-315).
	stopTriage, triageErr := wireInboxTriage(w, c, cfg, mongoSession, log)
	if triageErr != nil {
		log.Fatal("failed to wire inbox triage", zap.Error(triageErr))
	}
	defer stopTriage()
	stopPredict, predictErr := wireTierPredict(w, cfg, mongoSession, taskStorage, projStorage, publisher, log)
	if predictErr != nil {
		log.Fatal("failed to wire tier prediction", zap.Error(predictErr))
	}
	defer stopPredict()
	stopReview, reviewErr := wireTaskReview(w, c, cfg, mongoSession, taskStorage, projStorage, publisher, log)
	if reviewErr != nil {
		log.Fatal("failed to wire task review", zap.Error(reviewErr))
	}
	defer stopReview()
	defer wireContextReview(w, cfg, mongoSession, log)() // LLM merge review of new contexts (HERO-319)

	log.Info("starting waiter (Temporal worker)",
		zap.String("taskQueue", cfg.Temporal.TaskQueue),
		zap.String("namespace", cfg.Temporal.Namespace),
	)

	if err := w.Run(worker.InterruptCh()); err != nil {
		log.Error("worker error", zap.Error(err))
	}
}
