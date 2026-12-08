// Package apps — hub_routes.go registers all domain HTTP routes on the Fiber app.
// Extracted from NewHub to keep the main wiring function under 255 lines.
package apps

import (
	"context"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/ghinstall"
	githubapp "iamhero.dev/internal/github"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runsecrethandlers "iamhero.dev/internal/runsecret/handlers"

	"go.mongodb.org/mongo-driver/v2/bson"
	deliveryhandlers "iamhero.dev/internal/delivery/handlers"
	deliverysvc "iamhero.dev/internal/delivery/service"

	"iamhero.dev/internal/assistant"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/embedding"
	"iamhero.dev/internal/highlight"
	pushhandlers "iamhero.dev/internal/push/handlers"
	"iamhero.dev/internal/vault"
	"iamhero.dev/internal/vault/guide"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/oauth"
	"iamhero.dev/internal/public"

	agentapi "iamhero.dev/internal/agent/handlers/api"
	agentview "iamhero.dev/internal/agent/handlers/view"
	"iamhero.dev/internal/agentevent"
	eventhandlers "iamhero.dev/internal/agentevent/handlers"
	agentmsghandlers "iamhero.dev/internal/agentmsg/handlers"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/apitoken"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/billing"
	billingapi "iamhero.dev/internal/billing/handlers/api"
	billingview "iamhero.dev/internal/billing/handlers/view"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/gtd"
	gtdweb "iamhero.dev/internal/gtd/web"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/project"
	projectapi "iamhero.dev/internal/project/handlers/api"
	projectview "iamhero.dev/internal/project/handlers/view"
	"iamhero.dev/internal/reminder"
	reminderhandlers "iamhero.dev/internal/reminder/handlers"
	"iamhero.dev/internal/task"
	taskapi "iamhero.dev/internal/task/handlers/api"
	taskview "iamhero.dev/internal/task/handlers/view"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/internal/webhook"
)

// routeDeps carries pre-built handlers and service dependencies for route registration.
type routeDeps struct {
	sessions     *sessionWiring             // session records and device sign-in
	runners      *runnerhandlers.Handler    // Settings → Runners (HERO-156)
	runSecrets   *runsecrethandlers.Handler // Project → Run secrets (HERO-166)
	authView     *authapi.ViewHandler
	authAPI      *authapi.Handler
	authSvc      auth.AuthService
	projSvc      project.Service
	taskSvc      task.Service
	linkQueries  task.LinkQueries // tasks sharing a link (list page, link panel, MCP)
	commentSvc   task.CommentService
	billSvc      billing.Service
	ents         *entitlements.Service // plan and usage for the billing page (HERO-260)
	agentResult  *agentResult          // optional — nil only if agent init fails
	tokenSvc     apitoken.Service
	reminderSvc  reminder.Service
	inboxSvc     *inbox.Service
	gtdSvc       *gtd.Service
	webhookSvc   *webhook.Service // nil when disabled
	oauth        *oauth.Handler   // OAuth for MCP clients
	feedbackSvc  *feedback.Service
	attachSvc    *attachment.Service
	highlightSvc *highlight.Service    // overlay highlights on task text (HERO-86)
	embeddings   *embedding.Service    // semantic task search; nil = keywords only (HERO-104)
	vaults       *vault.Service        // vault file links (HERO-119)
	contexts     *contexts.Service     // context registry (HERO-319)
	push         *pushhandlers.Handler // Web Push settings and subscriptions (HERO-235)
	assistantSvc *assistant.Service
	agentEvents  agentevent.Service // Claude Code hook events
	liveness     agentevent.Reader
	agentRoutes  agentevent.Routes          // routing rules of the global hook mode
	agentSess    agentevent.ProjectSessions // project page: sessions caught by the rules
	agentInbox   *agentmsgsvc.Service       // messages to the agent holding a task (HERO-89)
	hookSessions agentmsghandlers.Sessions  // session → task binding for the hook channel
	deliverySvc  *deliverysvc.Service       // task delivery records and deploy markers (HERO-99/100)
	installSvc   *ghinstall.Service         // GitHub App installations bound to tenants (HERO-116)
	githubOAuth  *githubapp.OAuthClient     // App OAuth client of the install callback; nil when not configured
	transcripts  agentevent.Transcripts     // session transcripts (upload API, task page, MCP)
	liveHub      *live.Hub                  // SSE push hub
	baseURL      string                     // public app URL (APP_BASE_URL)
}

// registerRoutes registers all domain HTTP routes (auth, project, task, billing, agent)
// on the Fiber app. Public auth routes are registered first, then a protected group
// requires authentication for all remaining routes.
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
	projViewHandler := projectview.New(d.projSvc, log)

	// Inbound webhooks are public: the secret token in the URL authenticates.
	if d.webhookSvc != nil {
		webhook.NewHandler(d.webhookSvc).RegisterPublicRoutes(app)
	}

	// OAuth for MCP clients (public), and the 401 + discovery header that
	// tells an MCP client without a token where to sign in.
	d.oauth.RegisterRoutes(app)
	public.RegisterRoutes(app, d.baseURL, mcpserver.GuideText()) // /llm.md and /llms.txt for AI agents, no auth
	attachment.NewHandler(d.attachSvc, nil, nil).RegisterPublicRoutes(app)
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
	tokenhandlers.New(d.tokenSvc, d.projSvc, log).RegisterRoutes(protected)
	d.runners.RegisterProtectedRoutes(protected)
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
	highlight.NewHandler(d.highlightSvc, func(ctx context.Context, id string) (bson.ObjectID, error) {
		t, err := d.taskSvc.GetByID(ctx, id)
		if err != nil {
			return bson.ObjectID{}, err
		}
		return t.ID, nil
	}).RegisterRoutes(protected)
	assistant.NewHandler(d.assistantSvc).RegisterRoutes(protected)
	reminderhandlers.New(d.reminderSvc).RegisterRoutes(protected)
	d.push.RegisterRoutes(protected)
	inbox.NewHandler(d.inboxSvc).RegisterRoutes(protected)
	live.NewHandler(d.liveHub, log).WithTaskVisibility(taskVisibility(d.taskSvc)).RegisterRoutes(protected)
	eventhandlers.New(d.agentEvents).RegisterRoutes(protected)
	eventhandlers.NewTranscript(d.transcripts).RegisterRoutes(protected)
	eventhandlers.NewRoutes(d.agentRoutes).RegisterRoutes(protected)
	eventhandlers.NewSessions(d.agentSess, d.projSvc).RegisterRoutes(protected)
	agentmsghandlers.New(d.hookSessions, d.agentInbox).RegisterRoutes(protected)
	deliveryhandlers.New(d.deliverySvc).RegisterRoutes(protected)
	registerGitHubCallback(protected, d, log)
	gtd.NewAPIHandler(d.gtdSvc).RegisterRoutes(protected)
	if d.webhookSvc != nil {
		webhook.NewHandler(d.webhookSvc).RegisterRoutes(protected)
	}
	gtdOpts := withContextsPage([]gtdweb.HandlerOption{gtdweb.WithLiveness(d.liveness), gtdweb.WithLinkQueries(d.linkQueries), gtdweb.WithDeliveries(d.deliverySvc)}, d.contexts)
	if d.runners != nil && d.runners.Runs() != nil {
		gtdOpts = append(gtdOpts, gtdweb.WithWaitingRuns(gtdWaiting{svc: d.runners.Runs(), tasks: d.taskSvc}))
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
	taskView := taskview.New(d.taskSvc, d.projSvc, log).WithFiles(d.attachSvc).WithComments(d.commentSvc).WithLiveness(d.liveness)
	taskView.RegisterRoutes(protected)
	taskView.RegisterKeyRoute(protected) // /t/HERO-12, linked from markdown
	taskview.NewCommentHandler(d.commentSvc, d.taskSvc, log, taskview.WithAgentEvents(d.liveness), taskview.WithTranscripts(d.transcripts), taskview.WithDeliveries(d.deliverySvc)).RegisterRoutes(protected)
	taskapi.NewCommentHandler(d.commentSvc, log).RegisterRoutes(protected)
	if merger, err := tasksvc.NewMergeService(d.taskSvc, d.commentSvc, log.Named("merge")); err == nil {
		taskapi.NewMergeHandler(merger).RegisterRoutes(protected)
	} else {
		log.Error("task merge disabled", zap.Error(err))
	}
	taskview.NewReferenceHandler(d.taskSvc, log).RegisterRoutes(protected)
	taskview.NewLinkHandler(d.taskSvc, log).WithLinkQueries(d.linkQueries).RegisterRoutes(protected)
	if ed, ok := d.taskSvc.(task.ScenarioEditor); ok {
		taskview.NewScenarioHandler(d.taskSvc, ed, d.commentSvc).RegisterRoutes(protected) // HERO-139
	}
	if cr, ok := d.taskSvc.(task.CalibrationReader); ok {
		taskview.NewCalibrationHandler(cr).RegisterRoutes(protected) // HERO-143
	}
	taskview.NewSourceHandler(d.taskSvc).RegisterRoutes(protected)
	taskview.NewDeliveryHandler(d.taskSvc, d.deliverySvc, log).RegisterRoutes(protected)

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
