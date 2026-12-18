// Package apps — hub_routes.go registers all domain HTTP routes on the Fiber app.
// Extracted from NewHub to keep the main wiring function under 255 lines.
package apps

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	deliveryhandlers "iamhero.dev/internal/delivery/handlers"

	"iamhero.dev/internal/assistant"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/highlight"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/vault"
	"iamhero.dev/internal/vault/guide"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/public"

	agentapi "iamhero.dev/internal/agent/handlers/api"
	agentview "iamhero.dev/internal/agent/handlers/view"
	eventhandlers "iamhero.dev/internal/agentevent/handlers"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apps/config"
	authapi "iamhero.dev/internal/auth/handlers/api"
	authmw "iamhero.dev/internal/auth/middleware"
	billingapi "iamhero.dev/internal/billing/handlers/api"
	billingview "iamhero.dev/internal/billing/handlers/view"
	"iamhero.dev/internal/gtd"
	gtdweb "iamhero.dev/internal/gtd/web"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/live"
	projectapi "iamhero.dev/internal/project/handlers/api"
	projectview "iamhero.dev/internal/project/handlers/view"
	reminderhandlers "iamhero.dev/internal/reminder/handlers"
	"iamhero.dev/internal/task"
	taskapi "iamhero.dev/internal/task/handlers/api"
	roomview "iamhero.dev/internal/room/handlers/view"
	taskview "iamhero.dev/internal/task/handlers/view"
	tasksvc "iamhero.dev/internal/task/service"
	tiershandlers "iamhero.dev/internal/tasktier/handlers"
	"iamhero.dev/internal/webhook"
)

// registerRoutes registers all domain HTTP routes on the Fiber app: public auth
// routes first, then a protected group that requires authentication.
func registerRoutes(app *fiber.App, cfg *config.Config, log *zap.Logger, d *routeDeps) {
	// Auth routes (public, need session but not auth).
	d.authView.RegisterRoutes(app)
	d.authAPI.RegisterRoutes(app)
	d.sessions.device.RegisterPublicRoutes(app)
	if cfg.App.Env == "development" || cfg.App.Env == "test" {
		dev := authapi.NewDevHandler(d.authSvc, log) // E2E dev-login
		dev.SetSessions(d.sessions.svc)
		dev.RegisterRoutes(app)
	}

	projAPIHandler := projectapi.New(d.projSvc, log)
	projViewHandler := projectview.New(d.projSvc, log).WithPRD(d.prdSvc).WithKeyWatcher(d.keys)

	// Inbound webhooks are public: the secret token in the URL authenticates.
	if d.webhookSvc != nil {
		webhook.NewHandler(d.webhookSvc).RegisterPublicRoutes(app)
	}

	// OAuth for MCP clients (public), and the 401 + discovery header that
	// tells an MCP client without a token where to sign in.
	d.oauth.RegisterRoutes(app)
	public.RegisterRoutes(app, d.baseURL, mcpserver.GuideText()) // /llm.md and /llms.txt for AI agents, no auth
	attachment.NewHandler(d.attachSvc, nil, nil).RegisterPublicRoutes(app)
	page.NewHandler(d.pageSvc, nil, cfg.Pages.BaseURL).WithPublicOrigin(cfg.Pages.PublicBaseURL).RegisterPublicRoutes(app)
	vault.NewHandler(d.vaults).RegisterPublicRoutes(app) // enrol code / source token is the auth
	proxyGuide := guide.New("files-proxy")               // release dir next to the hub (cwd = current release)
	proxyGuide.RegisterPublicRoutes(app)
	app.Use("/mcp", d.oauth.Challenge())

	// Protected routes — require authentication.
	protected := app.Group("", authmw.RequireAuth())

	d.sessions.device.RegisterProtectedRoutes(protected)
	d.authView.SetVaults(profileVaults{svc: d.vaults, hub: d.baseURL})
	proxyGuide.RegisterRoutes(protected)
	d.authView.RegisterProtectedRoutes(protected)
	d.authAPI.RegisterProtectedRoutes(protected)

	projAPIHandler.RegisterRoutes(protected)
	projViewHandler.RegisterRoutes(protected)
	tierHandler := tiershandlers.New(d.tierSvc, d.projSvc, log.Named("tasktier")).WithTasks(d.taskSvc, d.tierSvc)
	if d.tierPredictor != nil { // a nil pointer in the interface would not be nil
		tierHandler.WithPredictions(d.tierPredictor)
	}
	tierHandler.WithCalibration(d.tierCalib).RegisterRoutes(protected)
	d.taskReview.RegisterRoutes(protected)
	tokenhandlers.New(d.tokenSvc, d.projSvc, log).RegisterRoutes(protected)
	d.runners.RegisterProtectedRoutes(protected)
	d.hookLogin.RegisterProtectedRoutes(protected)
	d.access.RegisterRoutes(protected)
	d.runSecrets.RegisterRoutes(protected)
	registerMCP(protected, d, log)
	vault.NewOpenHandler(d.vaults, d.taskSvc).RegisterRoutes(protected) // "open" on vault: task links
	feedbackEmail := func(ctx context.Context, userID string) (string, error) {
		u, err := d.authSvc.GetCurrentUser(ctx, userID)
		if err != nil {
			return "", err
		}
		return u.Email, nil
	}
	feedback.NewHandler(d.feedbackSvc, feedbackEmail, cfg.Feedback.AdminEmails()).RegisterRoutes(protected)
	// Both lookups go through the task/project services, so tenant and
	// token-area scoping apply to attachments too.
	taskExists := func(ctx context.Context, taskID string) (bson.ObjectID, error) {
		t, err := d.taskSvc.GetByID(ctx, taskID)
		if err != nil {
			return bson.ObjectID{}, err
		}
		return t.ProjectID, nil
	}
	projectExists := func(ctx context.Context, projectID string) error {
		_, err := d.projSvc.GetByID(ctx, projectID)
		return err
	}
	attachment.NewHandler(d.attachSvc, taskExists, projectExists).RegisterRoutes(protected)
	pageTask := func(ctx context.Context, id string) (string, error) {
		t, err := d.taskSvc.GetByID(ctx, id)
		if err != nil {
			return "", err
		}
		return t.Key, nil
	}
	pageByKey := func(ctx context.Context, key string) (bson.ObjectID, error) {
		t, err := d.taskSvc.GetByKey(ctx, key)
		if err != nil {
			return bson.ObjectID{}, err
		}
		return t.ID, nil
	}
	page.NewHandler(d.pageSvc, pageTask, cfg.Pages.BaseURL).WithPublicOrigin(cfg.Pages.PublicBaseURL).WithTaskByKey(pageByKey).WithUsage(d.ents).RegisterRoutes(protected)
	highlight.NewHandler(d.highlightSvc, func(ctx context.Context, id string) (bson.ObjectID, error) {
		t, err := d.taskSvc.GetByID(ctx, id)
		if err != nil {
			return bson.ObjectID{}, err
		}
		return t.ID, nil
	}).RegisterRoutes(protected)
	assistant.NewHandler(d.assistantSvc).RegisterRoutes(protected)
	reminderH := reminderhandlers.New(d.reminderSvc)
	if d.agentSessions.list != nil { // a typed nil would make the interface non-nil
		reminderH.WithSessions(d.agentSessions.list)
	}
	reminderH.RegisterRoutes(protected)
	reminderH.RegisterWebRoutes(protected) // Scheduled messages card of the task page
	d.push.RegisterRoutes(protected)
	inbox.NewHandler(d.inboxSvc).RegisterRoutes(protected)
	live.NewHandler(d.liveHub, log).WithTaskVisibility(taskVisibility(d.taskSvc)).RegisterRoutes(protected)
	eventhandlers.New(d.agentEvents).RegisterRoutes(protected)
	eventhandlers.NewTranscript(d.transcripts).RegisterRoutes(protected)
	eventhandlers.NewRoutes(d.agentRoutes).RegisterRoutes(protected)
	eventhandlers.NewSessions(d.agentSess, d.projSvc).RegisterRoutes(protected)
	registerSessionRoutes(protected, d.agentSessions, d.agentInbox, log)
	deliveryhandlers.New(d.deliverySvc).RegisterRoutes(protected)
	registerGitHubCallback(protected, d, log)
	gtd.NewAPIHandler(d.gtdSvc).RegisterRoutes(protected)
	if d.webhookSvc != nil {
		webhook.NewHandler(d.webhookSvc).RegisterRoutes(protected)
	}
	gtdOpts := withContextsPage([]gtdweb.HandlerOption{gtdweb.WithLiveness(d.liveness), gtdweb.WithLinkQueries(d.linkQueries), gtdweb.WithDeliveries(d.deliverySvc), gtdweb.WithTierViews(d.tierSvc)}, d.contexts)
	if d.runners != nil && d.runners.Runs() != nil {
		gtdOpts = append(gtdOpts, gtdweb.WithWaitingRuns(gtdWaiting{svc: d.runners.Runs(), tasks: d.taskSvc}))
	}
	if d.runners != nil && d.runners.LimitWarnings() != nil {
		gtdOpts = append(gtdOpts, gtdweb.WithLimitWarnings(limitLines{d.runners.LimitWarnings()}))
	}
	gtdweb.New(d.gtdSvc, d.taskSvc, d.projSvc, d.inboxSvc, d.reminderSvc, log.Named("gtd-web"), gtdOpts...).RegisterRoutes(protected)
	billingapi.New(d.billSvc, log).RegisterRoutes(protected)
	billingview.New(d.billSvc, log, billingview.WithUsage(d.ents)).RegisterRoutes(protected)

	// Task handler with optional planning service for auto-plan on creation.
	var taskOpts []taskapi.HandlerOption
	if d.agentResult != nil && d.agentResult.planningSvc != nil {
		taskOpts = append(taskOpts, taskapi.WithPlanningService(d.agentResult.planningSvc))
	}
	taskapi.New(d.taskSvc, log, taskOpts...).RegisterRoutes(protected)
	taskView := taskview.New(d.taskSvc, d.projSvc, log).WithFiles(d.attachSvc).WithComments(d.commentSvc).WithLiveness(d.liveness).WithPeople(d.people).WithKeyFinder(d.keys)
	taskView.RegisterRoutes(protected)
	taskView.RegisterKeyRoute(protected) // /t/HERO-12, linked from markdown
	registerTaskSearch(protected, d)     // top-bar search: /search, /search/results
	taskview.NewCommentHandler(d.commentSvc, d.taskSvc, log, taskview.WithAgentEvents(d.liveness), taskview.WithTranscripts(d.transcripts), taskview.WithDeliveries(d.deliverySvc), taskview.WithCommands(d.agentInbox)).RegisterRoutes(protected)
	taskapi.NewCommentHandler(d.commentSvc, log).RegisterRoutes(protected)
	if merger, err := tasksvc.NewMergeService(d.taskSvc, d.commentSvc, log.Named("merge")); err == nil {
		taskapi.NewMergeHandler(merger).RegisterRoutes(protected)
	} else {
		log.Error("task merge disabled", zap.Error(err))
	}
	taskview.NewReferenceHandler(d.taskSvc, log).RegisterRoutes(protected)
	taskview.NewLinkHandler(d.taskSvc, log).WithLinkQueries(d.linkQueries).RegisterRoutes(protected)
	if ed, ok := d.taskSvc.(task.ScenarioEditor); ok {
		taskview.NewScenarioHandler(d.taskSvc, ed, d.commentSvc).RegisterRoutes(protected)
	}
	if qd, ok := d.taskSvc.(task.QuestionDesk); ok {
		taskview.NewQuestionHandler(d.taskSvc, qd, d.commentSvc).RegisterRoutes(protected) // questions to the owner
	}
	if cr, ok := d.taskSvc.(task.CalibrationReader); ok {
		taskview.NewCalibrationHandler(cr).RegisterRoutes(protected)
	}
	taskview.NewSourceHandler(d.taskSvc).RegisterRoutes(protected)
	if mover, err := tasksvc.NewMoveService(d.taskSvc, d.commentSvc, log.Named("move")); err == nil {
		taskview.NewParentHandler(d.taskSvc, mover).RegisterRoutes(protected)
	} else {
		log.Error("task parent change disabled", zap.Error(err))
	}
	taskview.NewDeliveryHandler(d.taskSvc, d.deliverySvc, log).WithPeople(d.people).RegisterRoutes(protected)
	taskview.NewAssigneeHandler(d.taskSvc, d.people, log).RegisterRoutes(protected)
	rooms := roomService(d, log.Named("rooms-web"))
	if rooms != nil { // the room panel of the task page's room tab and of the project page
		roomview.New(rooms, d.taskSvc, d.projSvc, log).RegisterRoutes(protected)
	}
	registerTabNav(protected, d, rooms, log) // the room tab and the tab badges of the task page

	// Agent domain routes — stale detection, planning and plan review.
	if d.agentResult != nil {
		// Stale detection routes — always available (no LLM required).
		if d.agentResult.staleDetection != nil {
			agentapi.NewStaleHandler(d.agentResult.staleDetection, log).RegisterRoutes(protected)
		}
		// Planning routes — requires Temporal client.
		if d.agentResult.planningSvc != nil {
			agentapi.NewPlanningHandler(d.agentResult.planningSvc, log).RegisterRoutes(protected)
		}
		// Plan review routes — requires plan storage + task service.
		// The view handler also receives the planning service for trigger/status
		// endpoints that return HTML fragments (C2 fix: HTMX endpoints must return HTML).
		if d.agentResult.planReviewSvc != nil {
			agentapi.NewPlanReviewHandler(d.agentResult.planReviewSvc, log).RegisterRoutes(protected)
			agentview.NewPlanReviewViewHandler(d.agentResult.planReviewSvc, d.agentResult.planningSvc, log).RegisterRoutes(protected)
		}
	}
}
