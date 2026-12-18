// Package apps provides application wiring and HTTP server setup.
package apps

import (
	"context"
	"fmt"
	"time"

	adminstorage "iamhero.dev/internal/admin/storage"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/feedback"
	githubapp "iamhero.dev/internal/github"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assignnotify"
	"iamhero.dev/internal/inbox"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// NewHub creates and configures the Fiber application with all routes and middleware.
func NewHub(log *zap.Logger, cfg *config.Config, mongoSession *mg.Session) (*fiber.App, error) {
	app := fiber.New(hubConfig(log))
	base, err := startHub(app, log, cfg, mongoSession)
	if err != nil {
		return nil, err
	}
	pageSvc, rdb, publisher, wmPublisher := base.pageSvc, base.rdb, base.publisher, base.wmPublisher

	aw, err := wireAuth(cfg, rdb, mongoSession, wmPublisher, log)
	if err != nil {
		return nil, err
	}
	authSvc, viewHandler, authHandler := aw.svc, aw.view, aw.api
	userStorage, auditStorage, smtpSender := aw.users, aw.audit, aw.smtp

	// Limits of the public routes: the early part runs before any
	// route but /ready is registered, the late part after the auth
	// middlewares, so it can count signed-in users apart from anonymous IPs.
	limits := wirePublicLimits(cfg, rdb, smtpSender, log)
	app.Use(limits.early)

	startupCtx, startupCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer startupCancel()

	if idxErr := auditStorage.EnsureIndexes(startupCtx); idxErr != nil {
		return nil, fmt.Errorf("ensure audit indexes: %w", idxErr)
	}
	// Temporal client — optional; enables agent planning and plan review.
	temporalClient := wireTemporalClient(app, cfg, log)
	wireSignupNotice(cfg, aw.setSignupHook, temporalClient, log) // owner's new user notice

	projStorage := projectstore.NewMongoStorage(mongoSession, log)
	if idxErr := projStorage.EnsureIndexes(startupCtx); idxErr != nil {
		return nil, fmt.Errorf("ensure project indexes: %w", idxErr)
	}
	billSvc, err := wireBilling(startupCtx, mongoSession, projStorage, publisher, log)
	if err != nil {
		return nil, err
	}
	ents, err := wireEntitlements(billSvc, rdb, log) // plans and limits
	if err != nil {
		return nil, err
	}
	// The admin storage also answers "what rate level is this user": the
	// request limiter reads it, the owner changes it on /admin.
	adminStore := adminstorage.New(mongoSession)
	ents.SetRateTiers(adminStore)
	// Task storage — created before project service (needed for workflow validation).
	taskStorage := taskstore.NewMongoStorage(mongoSession, log)
	if err = ensureTaskIndexes(startupCtx, taskStorage); err != nil {
		return nil, err
	}

	projSvc, prdSvc, err := wireProjects(startupCtx, mongoSession, projStorage, taskStorage, publisher, billSvc, log)
	if err != nil {
		return nil, err
	}

	agentInbox, err := wireAgentInbox(startupCtx, mongoSession, taskStorage, log)
	if err != nil {
		return nil, err
	}
	// Everything that listens to task changes: the agent inbox, and the notice to a task's assignee.
	assignee := assignnotify.NewWatcher(log.Named("assignnotify"))
	watchers := task.Watchers{agentInbox, assignee}
	taskSvc, err := wireTaskService(startupCtx, mongoSession, taskStorage, projStorage, publisher, auditStorage, watchers, log)
	if err != nil {
		return nil, err
	}
	// Assignees are members of the request's tenant; the pages list the same people.
	people, err := newPeopleDirectory(mongoSession, userStorage, log)
	if err != nil {
		return nil, err
	}
	taskSvc.SetPeople(people)

	thoughtSvc, agentRes, err := wireAgentSide(startupCtx, mongoSession, billSvc, ents, taskSvc, temporalClient, publisher, taskStorage, projStorage, log)
	if err != nil {
		return nil, err
	}
	commentSvc, err := wireCommentService(startupCtx, mongoSession, taskStorage, publisher, watchers, log)
	if err != nil {
		return nil, err
	}
	taskSvc.SetNotes(commentSvc) // a parent that waits for owner answers says so in a comment

	inboxSvc, err := inbox.New(thoughtSvc, taskSvc, log.Named("inbox"))
	if err != nil {
		return nil, fmt.Errorf("init inbox: %w", err)
	}
	inboxSvc.SetComments(commentSvc) // add an item to a duplicate task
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
	notifyPages(pageSvc, liveHub)
	pageSvc.WithLimiter(entitlements.NewRedisRateLimiter(rdb)) // per-account brake on publishing pages
	pageSvc.WithAudit(auditStorage)                            // a line per saved page answer
	agentEvents, err := wireAgentEvents(startupCtx, mongoSession, taskSvc, projSvc, liveHub, log)
	if err != nil {
		return nil, err
	}
	wireProdChecks(taskSvc, ents, temporalClient, cfg, log)
	wireAssignNotify(assignee, temporalClient, cfg, log)
	reminderSvc, err := wireReminders(startupCtx, mongoSession, cfg, taskSvc, authSvc, billSvc, temporalClient, liveHub, log)
	if err != nil {
		return nil, err
	}
	files, err := wireFiles(startupCtx, temporalClient, mongoSession, cfg, ents, log)
	if err != nil {
		return nil, err
	}
	files.att.WithWatcher(agentInbox)
	wireServiceEntitlements(ents, tokenSvc, webhookSvc, files.att, pageSvc)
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

	deliverySvc, installSvc, githubOAuth, err := wireDelivery(startupCtx, mongoSession, agentEvents.store, taskStorage, inboxSvc, taskSvc, publisher, cfg.GitHubApp, log)
	if err != nil {
		return nil, err
	}
	wireGoalsChat(cfg, assistantSvc, projSvc, installSvc, log)
	tierSvc, err := wireTaskTier(startupCtx, mongoSession, cfg, installSvc, log)
	if err != nil {
		return nil, err
	}
	tierPredictor := hookTaskTier(taskSvc, tierSvc, temporalClient, mongoSession, cfg, log)
	tierCalib := wireTierCalibration(cfg, taskSvc, projSvc, mongoSession, log)
	hookProjectDelete(projSvc, tierSvc)
	githubapp.NewWebhook(cfg.GitHubApp.WebhookSecret, tierPushSink{Sink: deliverySvc, tiers: tierSvc, log: log}, log).Register(app) // signature is the auth
	// Runners: before the session and API token middlewares.
	runners, err := wireRunners(startupCtx, app, cfg, mongoSession, rdb, &runnerDeps{tasks: taskSvc, gtd: gtdSvc, temporal: temporalClient, routes: agentEvents.routes, installs: installSvc, deliveries: deliverySvc, tokens: tokenSvc, ents: ents, projects: projSvc, attachments: files.att, comments: commentSvc, live: liveHub, contexts: files.ctxs, tiers: tierSvc}, log)
	if err != nil {
		return nil, err
	}
	hookLogin, err := wireHookPair(app, cfg, rdb, tokenSvc, runners.Machines(), log)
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
	accessPage, err := wireAccess(rdb, sessions, tokenSvc, hookLogin, runners)
	if err != nil {
		return nil, err
	}
	useAuthMiddlewares(app, cfg, sessions, tokenhandlers.Middleware(tokenSvc, projSvc), rateLimitMiddleware(ents, rdb, log, limits.onRefused), limits.late, rdb, userStorage, aw.tenants, log)
	registerDemo(app, sessions, authSvc, rdb, log) // public "Try the demo"

	// Register all domain routes (auth, project, task, billing, agent).
	registerRoutes(app, cfg, log, &routeDeps{
		publisher:   publisher,
		oauth:       oauthHandler,
		feedbackSvc: feedbackSvc,
		attachSvc:   files.att, pageSvc: pageSvc, pagesBaseURL: cfg.Pages.BaseURL, vaults: files.vaults, push: files.push,
		highlightSvc: files.hl, embeddings: files.emb, contexts: files.ctxs,
		assistantSvc: assistantSvc, baseURL: cfg.App.BaseURL, sessions: sessions,
		runners: runners, runSecrets: runSecrets, hookLogin: hookLogin, access: accessPage,
		authView: viewHandler, authAPI: authHandler, authSvc: authSvc,
		projSvc: projSvc, prdSvc: prdSvc, taskSvc: taskSvc, people: people, keys: newKeyFinder(aw.tenants, taskSvc, projSvc), linkQueries: tasksvc.NewLinkQueryService(taskStorage),
		commentSvc: commentSvc, billSvc: billSvc, ents: ents, agentResult: agentRes, tokenSvc: tokenSvc,
		reminderSvc: reminderSvc, inboxSvc: inboxSvc, gtdSvc: gtdSvc, webhookSvc: webhookSvc,
		agentEvents: agentEvents.events, liveness: agentEvents.events, liveHub: liveHub,
		transcripts: agentEvents.transcripts, agentRoutes: agentEvents.routes, agentSess: agentEvents.routes,
		agentInbox: agentInbox, agentSessions: newSessionDeps(agentEvents.store, mongoSession, agentInbox, cfg.LLM.AnthropicKey, log),
		deliverySvc: deliverySvc, installSvc: installSvc, githubOAuth: githubOAuth, tierSvc: tierSvc, tierPredictor: tierPredictor,
		tierCalib:   tierCalib,
		sendLimiter: entitlements.NewRedisRateLimiter(rdb),
		tabSeen:     newTabSeenStore(mongoSession, log),
		taskReview:  newTaskReviewHandler(taskSvc, commentSvc, taskStorage, log),
	})
	registerTenants(app, aw.tenants, log)
	if err = registerAdmin(app, cfg, adminStore, authSvc, pageSvc, ents, temporalClient, log); err != nil {
		return nil, err
	}
	return app, nil
}
