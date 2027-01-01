// Package apps — hub_route_deps.go holds the dependencies route
// registration needs, kept apart from hub_routes.go to stay under the file
// size limit.
package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	pacesvc "iamhero.dev/internal/pace/service"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/testtrain"

	"iamhero.dev/internal/access"
	"iamhero.dev/internal/event"
	hookpairhandlers "iamhero.dev/internal/hookpair/handlers"
	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/wal"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/ghinstall"
	githubapp "iamhero.dev/internal/github"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnersvc "iamhero.dev/internal/runner/service"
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
	orchsvc "iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/page"

	"iamhero.dev/internal/agentevent"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/billing"
	deliveryhandlers "iamhero.dev/internal/delivery/handlers"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/project"
	releasesvc "iamhero.dev/internal/release/service"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task"
	taskstore "iamhero.dev/internal/task/storage"
	tenanthandlers "iamhero.dev/internal/tenants/handlers"
	"iamhero.dev/internal/webhook"
)

// routeDeps carries pre-built handlers and service dependencies for route registration.
type routeDeps struct {
	tests         *testtrain.Board           // the test jobs of tasks
	sessions      *sessionWiring             // session records and device sign-in
	runners       *runnerhandlers.Handler    // Settings → Runners
	runSecrets    *runsecrethandlers.Handler // Project → Run secrets
	access        *access.Handler            // the Access page of cards (/settings/access)
	hookLogin     *hookpairhandlers.Handler  // the "Connect a computer" page (/settings/hook-login, `iamhero login`)
	tenantPeople  *tenanthandlers.People     // Settings → Tenants and the invite link
	authView      *authapi.ViewHandler
	authAPI       *authapi.Handler
	authSvc       auth.AuthService
	projSvc       project.Service
	prdSvc        project.PRDService // project Goals page (PRD)
	taskSvc       task.Service
	keys          *keyFinder       // finds task and project keys across the person's tenants
	people        task.People      // who may be a task's assignee (the picker on the task page)
	names         task.Names       // names of the other people on the task page
	linkQueries   task.LinkQueries // tasks sharing a link (list page, link panel, MCP)
	readings      task.Readings    // reviews of a task's text before the work (MCP)
	handoffs      task.Handoffs    // tasks handed to a session, reviews in progress (MCP)
	coverageStore *taskstore.MongoStorage
	searchQueries task.SearchQueries // search candidates by stored words (top-bar search, MCP)
	commentSvc    task.CommentService
	holds         task.Holds // what tasks wait for (lists, task page, project page, MCP)
	billSvc       billing.Service
	ents          *entitlements.Service // plan and usage for the billing page
	agentResult   *agentResult          // optional — nil only if agent init fails
	tokenSvc      apitoken.Service
	memberKeys    apitoken.MemberKeys // members' keys, for the owner of a shared tenant
	reminderSvc   reminder.Service
	startedRuns   runnersvc.StartedRuns // runs that scheduled messages started
	inboxSvc      *inbox.Service
	gtdSvc        *gtd.Service
	webhookSvc    *webhook.Service // nil when disabled
	oauth         *oauth.Handler   // OAuth for MCP clients
	feedbackSvc   *feedback.Service
	attachSvc     *attachment.Service
	repoFiles     *repofile.Service     // copies of linked repo files; nil without the GitHub App
	pageSvc       *page.Service         // task pages: upload route and panel
	pagesBaseURL  string                // PAGES_BASE_URL; empty = task pages off
	publicPages   string                // PUBLIC_PAGES_BASE_URL; empty = public pages on the pages domain
	highlightSvc  *highlight.Service    // overlay highlights on task text
	embeddings    *embedding.Service    // semantic task search; nil = keywords only
	semantic      *embedding.Semantic   // stored meaning rankings for search; nil = keywords only
	vaults        *vault.Service        // vault file links
	contexts      *contexts.Service     // context registry
	push          *pushhandlers.Handler // Web Push settings and subscriptions
	assistantSvc  *assistant.Service
	agentEvents   agentevent.Service // Claude Code hook events
	liveness      agentevent.Reader
	agentRoutes   agentevent.Routes                          // routing rules of the global hook mode
	agentSess     agentevent.ProjectSessions                 // project page: sessions caught by the rules
	agentInbox    *agentmsgsvc.Service                       // messages to the agent holding a task
	agentSessions *sessionDeps                               // /sessions page, hook channel, dispatcher
	deliverySvc   *deliverysvc.Service                       // task delivery records and deploy markers
	pulls         mcpserver.PullRequests                     // opens the pull requests of tasks; nil = open_pr is not offered
	merges        mcpserver.Merges                           // judges pull requests again after a verdict; nil = nothing is merged
	releases      *releasesvc.Service                        // release candidate, holds and approvals
	repoSkips     deliveryhandlers.Skipped                   // why a deploy is not the production of a project with its repo
	paceCount     func(ctx context.Context)                  // counts the pace of the projects after a marker; nil = Temporal is off
	orchestrator  func(*routeDeps) (*orchsvc.Service, error) // the one orchestrator service; nil without a session list
	tierSvc       *tiersvc.Service                           // task tier sets
	tierCalib     *tiercalib.Service                         // tier calibration page per project
	tierPredictor *tierpredict.Starter                       // nil = tier prediction off
	installSvc    *ghinstall.Service                         // GitHub App installations bound to tenants
	githubOAuth   *githubapp.OAuthClient                     // App OAuth client of the install callback; nil when not configured
	transcripts   agentevent.Transcripts                     // session transcripts (upload API, task page, MCP)
	spend         spend.Reader                               // what a task cost: runs + session share (task page, MCP)
	reactions     reaction.Asked                             // automatic reviews of a task (task page, MCP)
	reportOpinion *reaction.SecondOpinion                    // checks who reviews a report (MCP)
	spendTotals   spend.TotalReader                          // what each of many tasks cost (weekly table of the project page)
	estimates     spend.EstimateReader                       // what the done tasks of a tier cost (task page, MCP)
	spendHours    spend.HourReader                           // the same by hour (chart of the project page)
	paces         *pacesvc.Reader                            // the daily pace counts (pace card); nil: no card
	liveHub       *live.Hub                                  // SSE push hub
	publisher     event.Publisher                            // domain events; rooms announce new lines on it
	scans         func(fiber.Router, *routeDeps) error       // the security scan card and its settings
	baseURL       string                                     // public app URL (APP_BASE_URL)
	sendLimiter   *entitlements.RedisRateLimiter             // per-sender and per-receiver brakes of send_session_message
	redis         *redis.Client                              // lock of the follow-ups of a review
	tabSeen       *taskstore.TabSeenMongoStorage             // when the owner last opened each task page tab (badges); nil = no badges
	walSvc        wal.Service                                // project WAL (MCP tools, project WAL page); nil = off
	taskReview    *reviewhandlers.Handler                    // the PRD review block of the task page and the owner's reversal

	installJobs *ghinstall.Jobs // installation verification queue
}
