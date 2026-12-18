// Package apps — hub_route_deps.go holds the dependencies route
// registration needs, kept apart from hub_routes.go to stay under the file
// size limit.
package apps

import (
	"iamhero.dev/internal/access"
	"iamhero.dev/internal/event"
	hookpairhandlers "iamhero.dev/internal/hookpair/handlers"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/ghinstall"
	githubapp "iamhero.dev/internal/github"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runsecrethandlers "iamhero.dev/internal/runsecret/handlers"
	reviewhandlers "iamhero.dev/internal/taskreview/handlers"

	deliverysvc "iamhero.dev/internal/delivery/service"
	tiersvc "iamhero.dev/internal/tasktier/service"
	"iamhero.dev/internal/tiercalib"
	"iamhero.dev/internal/tierpredict"

	"iamhero.dev/internal/assistant"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/embedding"
	"iamhero.dev/internal/highlight"
	pushhandlers "iamhero.dev/internal/push/handlers"
	"iamhero.dev/internal/vault"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/oauth"
	"iamhero.dev/internal/page"

	"iamhero.dev/internal/agentevent"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/task"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/webhook"
)

// routeDeps carries pre-built handlers and service dependencies for route registration.
type routeDeps struct {
	sessions      *sessionWiring             // session records and device sign-in
	runners       *runnerhandlers.Handler    // Settings → Runners
	runSecrets    *runsecrethandlers.Handler // Project → Run secrets
	access        *access.Handler            // the Access page of cards (/settings/access)
	hookLogin     *hookpairhandlers.Handler  // the "Connect a computer" page (/settings/hook-login, `iamhero login`)
	authView      *authapi.ViewHandler
	authAPI       *authapi.Handler
	authSvc       auth.AuthService
	projSvc       project.Service
	prdSvc        project.PRDService // project Goals page (PRD)
	taskSvc       task.Service
	keys          *keyFinder       // finds task and project keys across the person's tenants
	people        task.People      // who may be a task's assignee (the picker on the task page)
	linkQueries   task.LinkQueries // tasks sharing a link (list page, link panel, MCP)
	commentSvc    task.CommentService
	billSvc       billing.Service
	ents          *entitlements.Service // plan and usage for the billing page
	agentResult   *agentResult          // optional — nil only if agent init fails
	tokenSvc      apitoken.Service
	reminderSvc   reminder.Service
	inboxSvc      *inbox.Service
	gtdSvc        *gtd.Service
	webhookSvc    *webhook.Service // nil when disabled
	oauth         *oauth.Handler   // OAuth for MCP clients
	feedbackSvc   *feedback.Service
	attachSvc     *attachment.Service
	pageSvc       *page.Service         // task pages: upload route and panel
	pagesBaseURL  string                // PAGES_BASE_URL; empty = task pages off
	highlightSvc  *highlight.Service    // overlay highlights on task text
	embeddings    *embedding.Service    // semantic task search; nil = keywords only
	vaults        *vault.Service        // vault file links
	contexts      *contexts.Service     // context registry
	push          *pushhandlers.Handler // Web Push settings and subscriptions
	assistantSvc  *assistant.Service
	agentEvents   agentevent.Service // Claude Code hook events
	liveness      agentevent.Reader
	agentRoutes   agentevent.Routes              // routing rules of the global hook mode
	agentSess     agentevent.ProjectSessions     // project page: sessions caught by the rules
	agentInbox    *agentmsgsvc.Service           // messages to the agent holding a task
	agentSessions *sessionDeps                   // /sessions page, hook channel, dispatcher
	deliverySvc   *deliverysvc.Service           // task delivery records and deploy markers
	tierSvc       *tiersvc.Service               // task tier sets
	tierCalib     *tiercalib.Service             // tier calibration page per project
	tierPredictor *tierpredict.Starter           // nil = tier prediction off
	installSvc    *ghinstall.Service             // GitHub App installations bound to tenants
	githubOAuth   *githubapp.OAuthClient         // App OAuth client of the install callback; nil when not configured
	transcripts   agentevent.Transcripts         // session transcripts (upload API, task page, MCP)
	liveHub       *live.Hub                      // SSE push hub
	publisher     event.Publisher                // domain events; rooms announce new lines on it
	baseURL       string                         // public app URL (APP_BASE_URL)
	sendLimiter   *entitlements.RedisRateLimiter // per-sender and per-receiver brakes of send_session_message
	tabSeen       *taskstore.TabSeenMongoStorage // when the owner last opened each task page tab (badges); nil = no badges
	taskReview    *reviewhandlers.Handler        // the PRD review block of the task page and the owner's reversal
}
