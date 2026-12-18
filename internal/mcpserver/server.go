// Package mcpserver exposes the task tracker to AI agents over MCP
// (Model Context Protocol, streamable HTTP at /mcp).
//
// Agents authenticate with an API token (see internal/apitoken). The bearer
// middleware has already put tenant and actor into the request context by
// the time a tool runs, so tools call the ordinary task/project services and
// every change is attributed to the agent. Read tools need tasks:read, write
// tools need tasks:write.
//
// Tools are kept small and explicit (one action each) rather than one tool
// with an "action" switch: a model picks the right one from its name and
// gets a precise input schema for it.
package mcpserver

import (
	"context"
	"errors"
	"net/http"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/highlight"
	"iamhero.dev/internal/page"

	"iamhero.dev/internal/feedback"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/version"
)

// Config holds the services the tools call.
type Config struct {
	Tasks task.Service
	// People lists who can be assigned a task (the tenant's members); optional
	// (get_task then shows the assignee id only).
	People   task.People
	Comments task.CommentService
	// PRD proposes project PRD drafts; optional (propose_prd).
	PRD project.PRDService
	// LinkQueries finds tasks sharing a link; optional (list_tasks_by_link
	// is not offered without it).
	LinkQueries task.LinkQueries
	// LinkEditor adds/removes single links; optional (add_link, remove_link).
	LinkEditor task.LinkEditor
	// Messages is the agent inbox; optional (my_messages).
	Messages AgentMessages
	// Repos lists and edits a project's repos; optional (list_project_repos,
	// add_repo, remove_repo).
	Repos ProjectRepos
	// Deliveries reads task delivery records; optional (get_delivery, list_undeployed).
	Deliveries Deliveries
	// Runs reads the newest agent run of a task; optional (get_task "run").
	Runs Runs
	// VerifyTemplates are the runners' verify templates; optional.
	VerifyTemplates VerifyTemplateStore
	// SecretRuns: run tokens of runs that got secrets may not create tasks.
	SecretRuns SecretRunChecker
	Projects   project.Service
	// Merger merges duplicate tasks; optional (merge_tasks is not offered without it).
	Merger Merger
	// Mover changes a task's parent; optional (update_task parent_key is refused without it).
	Mover ParentMover
	// Inbox captures and processes inbox items; optional.
	Inbox *inbox.Service
	// GTD evaluates views such as next actions; optional.
	GTD *gtd.Service
	// Feedback stores agent reports about iamhero; optional (send_feedback).
	Feedback *feedback.Service
	// Attachments issues one-time image upload links; optional.
	Attachments *attachment.Service
	// Pages publishes agent-written HTML pages to a task (page_upload_url);
	// optional, and only offered with PagesBaseURL (the pages domain).
	Pages        *page.Service
	PagesBaseURL string
	// Highlights lists passages the owner marked on a task; optional
	// (get_task then has no highlights).
	Highlights *highlight.Service
	// Liveness tells whether a hooked agent session works on a task; optional
	// (get_task then has no agent_activity).
	Liveness agentevent.LivenessReader
	// Transcripts reads session transcripts; optional (list_task_sessions
	// and get_session_transcript are not offered without it).
	Transcripts agentevent.TranscriptReader
	// Sessions + SessionMessages back list_sessions / send_session_message;
	// optional, both are needed for the tools to be offered.
	Sessions        agentevent.SessionList
	SessionMessages SessionMessenger
	// Rooms backs room_post / room_read / room_unread; optional (the tools
	// need Sessions too for from_session_id).
	Rooms Rooms
	// SessionBinder links a session given as session_id to a claimed task;
	// optional (claim_task then ignores session_id).
	SessionBinder SessionBinder
	// Scheduled backs schedule_session_message / cancel_scheduled_message and
	// get_task's scheduled_messages; optional.
	Scheduled ScheduledMessages
	// Dispatcher backs dispatch_to_sessions; optional (needs an Anthropic key).
	Dispatcher Dispatcher
	// BaseURL is the public app URL, for links handed to agents.
	BaseURL string
	Logger  *zap.Logger
}

// Merger merges source tasks into a target task.
type Merger interface {
	Merge(ctx context.Context, targetID string, sourceIDs []string) (*taskmodel.Task, error)
}

// ParentMover updates a task whose input may move it under another parent
// (ParentTaskID "" = top level) and writes the history line of the move.
type ParentMover interface {
	Update(ctx context.Context, taskID string, input *task.UpdateInput) (*taskmodel.Task, error)
}

// Validate checks required dependencies.
func (c *Config) Validate() error {
	if c.Tasks == nil || c.Comments == nil || c.Projects == nil || c.Logger == nil {
		return errors.New("mcpserver: Tasks, Comments, Projects and Logger are required")
	}
	return nil
}

// Server holds the MCP server and its HTTP handler.
type Server struct {
	cfg    Config
	embed  Embeddings // semantic search; nil = keywords only (WithEmbeddings)
	vaults Vaults     // vault file links; nil = tools not offered (WithVaults)
	tiers  TierSets   // task tier sets for get_project; nil = not reported (WithTierSets)
	// sendLimit limits send_session_message; nil = not limited (WithSendLimiter).
	sendLimit SendLimiter
	mcp       *mcp.Server
	handler   http.Handler
}

// New builds the MCP server with all tools registered.
func New(cfg *Config) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Server{cfg: *cfg}
	s.mcp = mcp.NewServer(&mcp.Implementation{Name: "iamhero", Version: version.GitCommit}, &mcp.ServerOptions{
		Instructions: serverInstructions,
	})
	// One log line per tool call: who called which tool on which task.
	s.mcp.AddReceivingMiddleware(callLogMiddleware(cfg.Logger))
	s.registerReadTools()
	s.registerSearchTools()
	s.registerWriteTools()
	s.registerInboxTools()
	s.registerProjectTools()
	s.registerFeedbackTools()
	s.registerReviewTools()
	s.registerReportTools()
	s.registerAttachmentTools()
	s.registerPageTools()
	s.registerPageAnswerTool()
	s.registerAttachmentReadTools()
	s.registerAttachmentDeleteTool()
	s.registerSessionTools()
	s.registerLinkTools()
	s.registerLinkEditTools()
	s.registerMessageTools()
	s.registerSessionMessageTools()
	s.registerScheduledTools()
	s.registerRoomTools()
	s.registerDispatchTool()
	s.registerRepoTools()
	s.registerDeliveryTools()
	s.registerGuide()
	// Stateless: every POST is self-contained, so the hub keeps no MCP
	// session state and restarts or multiple instances need no stickiness.
	s.handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return s, nil
}

// serverInstructions tells the agent how the tracker is organised.
const serverInstructions = `iamhero is the user's personal task tracker (GTD style).
Call the "guide" tool (or read iamhero://guide) before your first change: it has the
agent workflow and a JSON call example for every tool.

Essentials:
- Address everything by key: projects like HERO, tasks like HERO-12. Dates are YYYY-MM-DD.
- Tags: "home", "client:acme" (key:value), nested contexts "errands/hardware".
- Statuses follow the project's workflow (default todo, in_progress, review, done).
  Move to review when you hand over; done is for the owner. A task cannot move to done
  while tasks it depends on are open.
- Working on a task: claim_task (a todo task moves to in_progress), comment_task for short
  notes (type progress / blocker), report_progress when you hand over (summary, done,
  verified, left, risks, commits), then status=review and release_task.
- Next actions: list_tasks {"view":"available","unclaimed":true}.
- Unsure where something belongs: add_to_inbox.
- Files: attachment_upload_url, then upload with curl (never send file bytes through MCP).
- If a tool fails, returns something odd, or a tool or field you need is missing,
  report it with send_feedback (bug / missing / confusing / idea).
- "not found" can also mean the task is outside the areas your token may see.`

// RegisterRoutes mounts POST /mcp on the protected group. The fiber request
// context (tenant, actor, token) is copied onto the net/http request because
// the adaptor builds a fresh one.
func (s *Server) RegisterRoutes(r fiber.Router) {
	r.Post("/mcp", func(c fiber.Ctx) error {
		ctx := c.Context()
		h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			s.handler.ServeHTTP(w, req.WithContext(withParentOf(carryAuth(req.Context(), ctx), s.parentOf)))
		})
		return adaptor.HTTPHandler(h)(c)
	})
}

// carryAuth copies the values the services need from the fiber context.
// Every value the storages or services read from ctx must be listed here —
// the MCP handler runs on a fresh net/http context. The area scope is the
// one that limits area-restricted tokens; dropping it would silently give
// them every area (TestCarryAuth guards it).
func carryAuth(dst, src context.Context) context.Context {
	dst = tenant.Set(dst, tenant.Get(src))
	dst = actor.Set(dst, actor.FromContext(src, tenant.Get(src)))
	if sc := areascope.From(src); sc != nil {
		dst = areascope.With(dst, sc)
	}
	return tokenhandlers.WithToken(dst, tokenhandlers.TokenFromContext(src))
}

// requireScope fails the tool call when the request's token lacks scope.
func requireScope(ctx context.Context, scope string) error {
	if !tokenhandlers.HasScope(ctx, scope) {
		return errx.Forbidden("api token lacks the " + scope + " scope")
	}
	return nil
}
