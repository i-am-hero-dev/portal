// Package main is the entry point for the waiter (Temporal worker).
//
// The waiter runs background work that must survive hub restarts: agent
// planning (LLM breaks a task into subtasks) and the daily stale-task scan.
// Later phases add reminders and repeating tasks here.
package main

import (
	"context"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/prodcheck"

	agentworkflows "iamhero.dev/internal/agent/temporal/workflows"
	"iamhero.dev/internal/apps/config"
	epicqawire "iamhero.dev/internal/epicqa/wire"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/temporaltrace"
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

	streams, err := event.NewWatermillPublisher(rdb, log)
	if err != nil {
		log.Fatal("failed to create watermill publisher", zap.Error(err))
	}
	defer streams.Close()

	// Task and project storage — shared by planning and stale detection.
	taskStorage := taskstore.NewMongoStorage(mongoSession, log)
	projStorage := projectstore.NewMongoStorage(mongoSession, log)

	c, err := client.Dial(client.Options{
		HostPort:  cfg.Temporal.Host,
		Namespace: cfg.Temporal.Namespace,
		Logger:    temporalzap.New(log),

		ContextPropagators: temporaltrace.ClientPropagators(),
	})
	if err != nil {
		log.Fatal("failed to connect to Temporal", zap.Error(err))
	}
	defer c.Close()

	nudges := newOrchestratorNudges(mongoSession, c, cfg, log)
	publisher := readAfterVerdict(mongoSession, c, cfg, nudges.Publisher(streams), log)
	publisher = epicqawire.Watch(cfg.EpicQA.On, mongoSession, publisher, log) // before anything keeps it

	report, fatal := onFatal(log)
	w := worker.New(c, cfg.Temporal.TaskQueue, worker.Options{
		Interceptors: temporaltrace.WorkerInterceptors(log), OnFatalError: report,
	})

	(&agentworkflows.PlanningWorkflow{}).Register(w)
	planCleanup, planErr := wirePlanningActivities(ctx, w, cfg, mongoSession, taskStorage, projStorage, publisher, log)
	if planErr != nil {
		log.Fatal("failed to wire planning activities", zap.Error(planErr))
	}
	defer planCleanup()

	// Reminders — delivered by email (via the hub's email event handler) or webhook.
	runsClient, err := dialRuns(cfg, log)
	if err != nil {
		log.Fatal("failed to connect to Temporal for runs", zap.Error(err))
	}
	defer runsClient.Close()
	starter, err := newScheduledStart(mongoSession, rdb, runsClient, projStorage, publisher, log)
	if err != nil {
		log.Fatal("failed to wire scheduled starts", zap.Error(err))
	}
	if remErr := wireReminderWorker(ctx, w, cfg, mongoSession, taskStorage, starter, publisher, log); remErr != nil {
		log.Fatal("failed to wire reminders", zap.Error(remErr))
	}
	prodcheck.Register(w, taskStorage, publisher, prodcheck.New(), closesAfterChecks(c, cfg)) // @prod scenario checks
	wireTranscriptJob(w, mongoSession, log)
	wireMagicLinkMail(w, cfg, rdb, log)
	if err = wireAttachmentUploads(w, c, cfg, mongoSession, rdb, taskStorage, projStorage, publisher, log); err != nil {
		log.Error("direct attachment uploads unavailable", zap.Error(err))
	}
	if err = wireReleaseManifest(ctx, w, c, cfg, mongoSession); err != nil {
		log.Warn("runner manifest schedule unavailable", zap.Error(err))
	}
	wireWebhookDelivery(w, cfg, mongoSession, rdb, publisher, log)
	if err = wirePushTest(ctx, w, cfg, mongoSession, rdb, publisher, log); err != nil {
		log.Warn("push test workflow unavailable", zap.Error(err))
	}
	if err = wireGoalsSkill(ctx, w, c, cfg, mongoSession, rdb, log); err != nil {
		log.Warn("goals skill refresh unavailable", zap.Error(err))
	}
	if err = wireGitHubInstall(w, c, cfg, mongoSession, rdb, projStorage, log); err != nil {
		log.Fatal("failed to wire GitHub installation verification", zap.Error(err))
	}
	if err = wireDispatch(w, c, cfg, mongoSession, taskStorage, log); err != nil {
		log.Fatal("failed to wire dispatch", zap.Error(err))
	}
	if err = wireAdminHealth(ctx, w, c, cfg.Temporal.TaskQueue, mongoSession); err != nil {
		log.Warn("admin health sampler schedule unavailable", zap.Error(err))
	}
	if snErr := wireSignupNotice(ctx, w, cfg, mongoSession, publisher, log); snErr != nil {
		log.Fatal("failed to wire the new user notice", zap.Error(snErr))
	}
	if anErr := wireAssignNotify(ctx, w, cfg, mongoSession, log); anErr != nil {
		log.Fatal("failed to wire assignee notices", zap.Error(anErr))
	}
	if lvErr := wireLeaving(ctx, w, c, runsClient, cfg, mongoSession, taskStorage, projStorage, publisher, log); lvErr != nil {
		log.Fatal("failed to wire the cleanup after a member leaves", zap.Error(lvErr))
	}
	if lwErr := wireLimitsAndChecks(ctx, w, c, cfg, mongoSession, log); lwErr != nil {
		log.Fatal("failed to wire limit warnings or the expiry of rules checks", zap.Error(lwErr))
	}
	if wdErr := wireWatchdog(ctx, w, c, cfg, mongoSession, nudges.Tenant, log); wdErr != nil {
		log.Fatal("failed to wire session watchdog", zap.Error(wdErr))
	}
	if wcErr := wireWeekCounts(ctx, w, c, cfg, mongoSession, log); wcErr != nil {
		log.Fatal("failed to wire runner session counts", zap.Error(wcErr))
	}
	if pcErr := wirePace(ctx, w, c, cfg, mongoSession, projStorage, log); pcErr != nil {
		log.Fatal("failed to wire the pace of the projects", zap.Error(pcErr))
	}
	if shErr := wireSpendHours(ctx, w, c, cfg, mongoSession, publisher, log); shErr != nil {
		log.Fatal("failed to wire spend by hour", zap.Error(shErr))
	}
	claims, claimErr := newRunClaimReleaser(mongoSession, taskStorage, projStorage, publisher, log)
	if claimErr != nil {
		log.Fatal("run claim releaser", zap.Error(claimErr))
	}
	orch, orchErr := newOrchestrator(ctx, c, runsClient, cfg, mongoSession, rdb, projStorage, claims, publisher, nudges, log)
	if orchErr != nil {
		log.Fatal("failed to init the orchestrators", zap.Error(orchErr))
	}
	// Auto-merge of agent PRs; off without the GitHub App key.
	if amErr := wireAutoMerge(w, c, runsClient, cfg, mongoSession, rdb, taskStorage, projStorage, orch, publisher, log); amErr != nil {
		log.Fatal("failed to wire auto-merge", zap.Error(amErr))
	}
	waits, waitsErr := newClaimWaits(mongoSession, projStorage, publisher, log)
	if waitsErr != nil {
		log.Fatal("failed to init the release of waiting claims", zap.Error(waitsErr))
	}
	orchEnded, orchErr := wireOrchestrator(ctx, w, c, orch, nudges, waits, cfg, log)
	if orchErr != nil {
		log.Fatal("failed to wire the orchestrators", zap.Error(orchErr))
	}
	reviewEnded, reviewErr := newCommitReviewEnds(ctx, mongoSession, taskStorage, orch, publisher, log)
	if reviewErr != nil {
		log.Fatal("failed to wire commit reviews", zap.Error(reviewErr))
	}
	stopRuns, runErr := startRunWorker(ctx, runsClient, cfg, mongoSession, publisher, claims, both(reviewEnded, orchEnded), log)
	if runErr != nil {
		log.Fatal("failed to start run worker", zap.Error(runErr))
	}
	defer stopRuns()

	// Stale detection — daily cron to detect inactive tasks across all projects.
	if staleErr := wireStaleDetection(ctx, w, c, cfg.Temporal.TaskQueue, mongoSession, taskStorage, projStorage, publisher, log); staleErr != nil {
		log.Fatal("failed to wire stale detection", zap.Error(staleErr))
	}

	wireRedisAlarm(ctx, w, c, cfg.Temporal.TaskQueue, rdb, log)
	// The shared demo is rebuilt from the seed every hour.
	if demoErr := wireDemoReset(w, c, cfg, mongoSession, log); demoErr != nil {
		log.Fatal("failed to wire demo reset", zap.Error(demoErr))
	}

	// Task embedding for semantic search: Store on this queue, CPU embed worker.
	stopEmbed, embedErr := wireEmbeddings(w, c, cfg, mongoSession, publisher, log)
	if embedErr != nil {
		log.Fatal("failed to wire embeddings", zap.Error(embedErr))
	}
	defer stopEmbed()

	// Inbox triage: a suggestion for every new inbox item.
	stopTriage, triageErr := wireInboxTriage(w, c, cfg, mongoSession, log)
	if triageErr != nil {
		log.Fatal("failed to wire inbox triage", zap.Error(triageErr))
	}
	defer stopTriage()
	stopPredict, predictErr := wireTierPredict(w, c, cfg, mongoSession, taskStorage, projStorage, publisher, log)
	if predictErr != nil {
		log.Fatal("failed to wire tier prediction", zap.Error(predictErr))
	}
	defer stopPredict()
	stopReview, reviewErr := wireTaskReview(w, c, cfg, mongoSession, taskStorage, projStorage, publisher, log)
	if reviewErr != nil {
		log.Fatal("failed to wire task review", zap.Error(reviewErr))
	}
	defer stopReview()
	stopQuestions, questionsErr := wireQuestionTriage(w, c, cfg, mongoSession, rdb, taskStorage, projStorage, publisher, log)
	if questionsErr != nil {
		log.Fatal("failed to wire question triage", zap.Error(questionsErr))
	}
	defer stopQuestions()
	defer wireContextReview(w, cfg, mongoSession, publisher, log)() // LLM merge review of new contexts

	log.Info("starting waiter (Temporal worker)",
		zap.String("taskQueue", cfg.Temporal.TaskQueue),
		zap.String("namespace", cfg.Temporal.Namespace),
	)

	if err := serve(w, fatal, worker.InterruptCh(), os.Getenv(readyFileEnv)); err != nil {
		log.Error("worker error", zap.Error(err))
	}
}
