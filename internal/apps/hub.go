// Package apps provides application wiring and HTTP server setup.
package apps

import (
	"context"
	"fmt"
	"time"

	"iamhero.dev/internal/feedback"
	githubapp "iamhero.dev/internal/github"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/apps/metrics"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/inbox"
	projectsvc "iamhero.dev/internal/project/service"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/publiclimit"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/mg"
	staticfs "iamhero.dev/static"
)

// NewHub creates and configures the Fiber application with all routes and middleware.
func NewHub(log *zap.Logger, cfg *config.Config, mongoSession *mg.Session) (*fiber.App, error) {
	app := fiber.New(hubConfig(log))

	app.Use(fiberzap.New(log))
	app.Use(versionHeader) // stale-tab reload after a deploy, hub_version.go

	// Static assets (compiled CSS, images, etc.) — embedded in binary via embed.FS
	app.Get("/static/*", static.New("", static.Config{
		FS: staticfs.FS,
	}))

	app.Get("/healthz", healthHandler)
	app.Get("/version", versionHandler) // /ready registered below after Redis init
	app.Get("/metrics", metrics.Handler())

	// Public landing page, robots.txt, and root-level static files (favicon, etc.)
	registerPublicRoutes(app)

	// Redis client for session/state/magic-link
	rdbOpts, err := redis.ParseURL(cfg.Redis.URI)
	if err != nil {
		return nil, fmt.Errorf("parse redis URL: %w", err)
	}
	rdb := redis.NewClient(rdbOpts)

	app.Hooks().OnPreShutdown(func() error {
		log.Info("closing redis client")
		return rdb.Close()
	})

	// IP limits on the routes that need no login (HERO-265); before any of
	// them is registered, so Fiber runs it first.
	app.Use(publiclimit.New(entitlements.NewRedisRateLimiter(rdb), log.Named("publiclimit"), publiclimit.DefaultRules()))

	// Readiness probe — checks MongoDB and Redis connectivity
	app.Get("/ready", readyHandler(mongoSession.Client(), rdb))

	// Event publisher — use Watermill (Redis Streams) when available, fall back to noop.
	publisher, wmPublisher := newPublisher(app, rdb, log)

	aw, err := wireAuth(cfg, rdb, mongoSession, wmPublisher, log)
	if err != nil {
		return nil, err
	}
	authSvc, viewHandler, authHandler := aw.svc, aw.view, aw.api
	userStorage, auditStorage, smtpSender := aw.users, aw.audit, aw.smtp

	startupCtx, startupCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer startupCancel()

	if idxErr := auditStorage.EnsureIndexes(startupCtx); idxErr != nil {
		return nil, fmt.Errorf("ensure audit indexes: %w", idxErr)
	}
	// Temporal client — optional; enables agent planning and plan review.
	temporalClient := wireTemporalClient(app, cfg, log)

	projStorage := projectstore.NewMongoStorage(mongoSession, log)
	if idxErr := projStorage.EnsureIndexes(startupCtx); idxErr != nil {
		return nil, fmt.Errorf("ensure project indexes: %w", idxErr)
	}
	billSvc, err := wireBilling(startupCtx, mongoSession, projStorage, publisher, log)
	if err != nil {
		return nil, err
	}
	ents, err := wireEntitlements(billSvc, rdb, log) // plans and limits (HERO-260)
	if err != nil {
		return nil, err
	}
	// Task storage — created before project service (needed for workflow validation).
	taskStorage := taskstore.NewMongoStorage(mongoSession, log)
	if idxErr := taskStorage.EnsureIndexes(startupCtx); idxErr != nil {
		return nil, fmt.Errorf("ensure task indexes: %w", idxErr)
	}
	if idxErr := taskStorage.EnsureRecoveryIndexes(startupCtx); idxErr != nil {
		return nil, fmt.Errorf("ensure task recovery indexes: %w", idxErr)
	}

	projSvc, err := projectsvc.New(projectsvc.Config{
		Storage:        projStorage,
		TaskStorage:    taskStorage,
		Logger:         log,
		Publisher:      publisher,
		BillingChecker: billSvc,
	})
	if err != nil {
		return nil, fmt.Errorf("init project service: %w", err)
	}

	agentInbox, err := wireAgentInbox(startupCtx, mongoSession, taskStorage, log)
	if err != nil {
		return nil, err
	}
	taskSvc, err := wireTaskService(startupCtx, mongoSession, taskStorage, projStorage, publisher, auditStorage, agentInbox, log)
	if err != nil {
		return nil, err
	}

	thoughtSvc, thErr := wireThoughtDomain(startupCtx, mongoSession, publisher, log)
	if thErr != nil {
		return nil, thErr
	}
	agentRes, agErr := wireAgentDomain(startupCtx, mongoSession, publisher, taskStorage, projStorage, log)
	if agErr != nil {
		return nil, agErr
	}

	// Planning service — optional, requires Temporal client.
	planningSvc, planErr := wirePlanningDomain(startupCtx, mongoSession, billSvc, ents, taskSvc, temporalClient, publisher, log)
	if planErr != nil {
		return nil, planErr
	}
	if agentRes != nil {
		agentRes.planningSvc = planningSvc
	}

	// Plan review service — optional, requires planning domain.
	planReviewSvc, prErr := wirePlanReviewDomain(startupCtx, mongoSession, taskSvc, temporalClient, publisher, log)
	if prErr != nil {
		return nil, prErr
	}
	if agentRes != nil {
		agentRes.planReviewSvc = planReviewSvc
	}
	commentSvc, err := wireCommentService(startupCtx, mongoSession, taskStorage, publisher, agentInbox, log)
	if err != nil {
		return nil, err
	}

	inboxSvc, err := inbox.New(thoughtSvc, taskSvc, log.Named("inbox"))
	if err != nil {
		return nil, fmt.Errorf("init inbox: %w", err)
	}
	inboxSvc.SetComments(commentSvc) // add an item to a duplicate task (HERO-315)
	gtdSvc, err := wireGTD(startupCtx, mongoSession, taskSvc, projSvc, log)
	if err != nil {
		return nil, err
	}
	webhookSvc, err := wireWebhooks(startupCtx, mongoSession, keyring(cfg, log), inboxSvc, log)
	if err != nil {
		return nil, err
	}
	tokenSvc, err := wireAPITokens(startupCtx, mongoSession, log)
	if err != nil {
		return nil, err
	}
	// One spelling per area: tokens and the focus reuse the project spelling.
	tokenSvc.SetAreaCanon(projSvc.CanonicalArea)
	viewHandler.SetAreaCanon(projSvc.CanonicalArea)
	liveHub := wireLive(app, rdb, wmPublisher != nil, log)
	agentEvents, err := wireAgentEvents(startupCtx, mongoSession, taskSvc, projSvc, liveHub, log)
	if err != nil {
		return nil, err
	}
	wireProdChecks(taskSvc, ents, temporalClient, cfg, log)
	reminderSvc, err := wireReminders(startupCtx, mongoSession, cfg, taskSvc, authSvc, billSvc, temporalClient, log)
	if err != nil {
		return nil, err
	}
	files, err := wireFiles(startupCtx, temporalClient, mongoSession, cfg, ents, log)
	if err != nil {
		return nil, err
	}
	files.att.WithWatcher(agentInbox)
	wireServiceEntitlements(ents, tokenSvc, webhookSvc, files.att)
	assistantSvc, err := wireAssistant(startupCtx, mongoSession, cfg, taskSvc, tokenSvc, files.att, log)
	if err != nil {
		return nil, err
	}
	assistantSvc.WithEntitlements(ents)
	feedbackSvc := feedback.New(mongoSession)
	if err = feedbackSvc.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure feedback indexes: %w", err)
	}
	setFeedbackDevelopers(feedbackSvc, cfg, authSvc, liveHub)
	oauthHandler, err := wireOAuth(startupCtx, mongoSession, cfg, tokenSvc, projSvc, log)
	if err != nil {
		return nil, err
	}

	// Event router — subscribes to domain events and dispatches to handlers.
	maybeStartEventRouter(app, rdb, smtpSender, webhookSvc, wmPublisher, log)

	deliverySvc, installSvc, githubOAuth, err := wireDelivery(startupCtx, mongoSession, agentEvents.store, taskStorage, inboxSvc, taskSvc, cfg.GitHubApp, log)
	if err != nil {
		return nil, err
	}
	githubapp.NewWebhook(cfg.GitHubApp.WebhookSecret, deliverySvc, log).Register(app) // signature is the auth
	// Runners (HERO-156): before the session and API token middlewares.
	runners, err := wireRunners(startupCtx, app, cfg, mongoSession, rdb, &runnerDeps{tasks: taskSvc, gtd: gtdSvc, temporal: temporalClient, routes: agentEvents.routes, installs: installSvc, deliveries: deliverySvc, tokens: tokenSvc, ents: ents, projects: projSvc, attachments: files.att, live: liveHub, contexts: files.ctxs}, log)
	if err != nil {
		return nil, err
	}
	runSecrets, err := wireRunSecrets(startupCtx, mongoSession, runners, projSvc, taskSvc, log)
	if err != nil {
		return nil, err
	}
	// Session middleware — registered after webhook routes to avoid session overhead.
	sessions, err := wireSessions(startupCtx, cfg, rdb, mongoSession, aw, projSvc, log)
	if err != nil {
		return nil, err
	}
	useAuthMiddlewares(app, cfg, sessions, tokenhandlers.Middleware(tokenSvc, projSvc), rateLimitMiddleware(ents, rdb, log), rdb, userStorage, log)
	registerDemo(app, sessions, authSvc, rdb, log) // public "Try the demo" (HERO-259)

	// Register all domain routes (auth, project, task, billing, agent).
	registerRoutes(app, cfg, log, &routeDeps{
		oauth:       oauthHandler,
		feedbackSvc: feedbackSvc,
		attachSvc:   files.att, vaults: files.vaults, push: files.push,
		highlightSvc: files.hl, embeddings: files.emb, contexts: files.ctxs,
		assistantSvc: assistantSvc, baseURL: cfg.App.BaseURL, sessions: sessions,
		runners: runners, runSecrets: runSecrets,
		authView: viewHandler, authAPI: authHandler, authSvc: authSvc,
		projSvc: projSvc, taskSvc: taskSvc, linkQueries: tasksvc.NewLinkQueryService(taskStorage),
		commentSvc: commentSvc, billSvc: billSvc, ents: ents, agentResult: agentRes, tokenSvc: tokenSvc,
		reminderSvc: reminderSvc, inboxSvc: inboxSvc, gtdSvc: gtdSvc, webhookSvc: webhookSvc,
		agentEvents: agentEvents.events, liveness: agentEvents.events, liveHub: liveHub,
		transcripts: agentEvents.transcripts, agentRoutes: agentEvents.routes, agentSess: agentEvents.routes,
		agentInbox: agentInbox, hookSessions: agentEvents.store,
		deliverySvc: deliverySvc, installSvc: installSvc, githubOAuth: githubOAuth,
	})
	return app, nil
}
