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
	"errors"
	"net/http"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/spend"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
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
	PRD           project.PRDService
	LinkQueries   task.LinkQueries // tasks sharing a link (list_tasks_by_link); optional
	FollowUps     FollowUps        // keeps the follow_ups of a verdict; they are refused without it
	Coverage      followup.Lookup
	SearchQueries task.SearchQueries // search_tasks candidates by stored words; optional
	RepoFiles     RepoFiles          // copies of linked repo files; optional
	LinkEditor    task.LinkEditor    // add_link, remove_link; optional
	// Messages is the agent inbox; optional (my_messages).
	Messages  AgentMessages
	Handoffs  task.Handoffs  // assignments and reviews in progress; optional
	Holds     task.Holds     // what tasks wait for; optional
	ReviewLog task.ReviewLog // list_verdicts, review_history; optional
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
	Inbox Inbox
	// GTD evaluates views such as next actions; optional.
	GTD Views
	// Feedback stores agent reports about iamhero; optional (send_feedback).
	Feedback Feedback
	// Attachments issues one-time image upload links; optional.
	Attachments Attachments
	// Pages publishes agent-written HTML pages to a task (page_upload_url);
	// optional, and only offered with PagesBaseURL (the pages domain).
	Pages        Pages
	PagesBaseURL string
	// PublicPagesBaseURL is the site public pages are served on
	// (PUBLIC_PAGES_BASE_URL); empty = the pages domain serves them too.
	PublicPagesBaseURL string
	// Highlights lists passages the owner marked on a task; optional
	// (get_task then has no highlights).
	Highlights Highlights
	Liveness   agentevent.LivenessReader // whether a hooked session works on a task (get_task "agent_activity"); optional
	// Transcripts reads session transcripts; optional (list_task_sessions
	// and get_session_transcript are not offered without it).
	Transcripts agentevent.TranscriptReader
	Spend       spend.Reader         // what a task cost (get_task "spend"); optional
	Estimates   spend.EstimateReader // what done tasks of the tier cost (get_task "estimate"); optional
	Reactions   Reactions            // the task's automatic reviews (get_task "reactions"); optional
	ReviewTurns reaction.Turns       // one verdict of a task is stored at a time; nil: no lock
	Tests       Tests                // the task's test jobs (get_task "tests"); optional
	// Sessions + SessionMessages back list_sessions / send_session_message;
	// optional, both are needed for the tools to be offered.
	Sessions        agentevent.SessionList
	SessionMessages SessionMessenger
	// HostedRuns finds the hosted orchestrators, which no hook reports; optional.
	HostedRuns agentevent.HostedRuns
	// Rooms backs room_post / room_read / room_unread; optional (the tools
	// need Sessions too for from_session_id).
	Rooms Rooms
	// WAL backs wal_append / wal_read; optional.
	WAL WAL
	// SessionBinder links a session given as session_id to a claimed task;
	// optional (claim_task then ignores session_id).
	SessionBinder SessionBinder
	// SessionReleaser is the other side of SessionBinder, for release_task; optional.
	SessionReleaser SessionReleaser
	// Scheduled backs schedule_session_message / cancel_scheduled_message and
	// get_task's scheduled_messages; optional.
	Scheduled ScheduledMessages
	// Dispatcher backs dispatch_to_sessions; optional (needs an Anthropic key).
	Dispatcher Dispatcher
	// BaseURL is the public app URL, for links handed to agents.
	BaseURL string
	Logger  *zap.Logger
}

func (c *Config) Validate() error {
	if c.Tasks == nil || c.Comments == nil || c.Projects == nil || c.Logger == nil {
		return errors.New("mcpserver: Tasks, Comments, Projects and Logger are required")
	}
	return nil
}

// Server holds the MCP server and its HTTP handler.
type Server struct {
	hosted        HostedReviews // Codex reviews on the owner's runner; optional
	reader        TaskReader    // reviews of a task's text; nil = nothing is held back (WithTaskReader)
	pulls         PullRequests  // opens the pull requests of tasks; nil = open_pr is not offered (WithPullRequests)
	merges        Merges        // judges pull requests again after a verdict; optional (WithMerges)
	orchestrators Orchestrators // orchestrator settings; nil = tools not offered (WithOrchestrators)
	cfg           Config
	embed         Embeddings        // stored related lists; nil = keywords only (WithEmbeddings)
	semantic      Semantic          // stored meaning rankings for search_tasks (WithSemantic)
	vaults        Vaults            // vault file links; nil = tools not offered (WithVaults)
	paces         Paces             // the pace of a project for get_project; nil = not reported (WithPaces)
	tiers         TierSets          // task tier sets for get_project; nil = not reported (WithTierSets)
	noTier        PredictionReasons // why a task has no predicted tier; nil = not reported
	settings      ProjectSettings   // project settings for get_project; nil = not reported
	closeRule     CloseRule         // closes a task on the ok of its report; optional (WithCloseRule)
	reportOpinion ReportOpinion     // checks the model of who reviews a report (WithReportOpinion)
	releases      Releases          // release candidate; nil = tools not offered (WithReleases)
	sendLimit     SendLimiter       // limits send_session_message; nil = not limited
	news          *toolNews         // tells running sessions to read the tools again after a deploy; nil = not told (WithToolNews)
	mcp           *mcp.Server
	handler       http.Handler
}

// New builds the MCP server with all tools registered.
func New(cfg *Config) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Server{cfg: *cfg}
	s.mcp = mcp.NewServer(&mcp.Implementation{Name: "iamhero", Version: version.GitCommit}, &mcp.ServerOptions{
		Instructions: serverInstructions,
		SchemaCache:  schemaCache,
	})
	// One log line per tool call: who called which tool on which task.
	s.mcp.AddReceivingMiddleware(callLogMiddleware(cfg.Logger), new(writtenTools).middleware, roleToolsOnly)
	s.registerReadTools()
	s.registerSearchTools()
	s.registerWriteTools()
	s.registerInboxTools()
	s.registerProjectTools()
	s.registerFeedbackTools()
	s.registerReviewTools()
	s.registerReviewLogTools()
	s.registerHandoffTools()
	s.registerReportTools()
	s.registerAttachmentTools()
	s.registerPageTools()
	s.registerPageManageTools()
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
	s.registerWALTools()
	s.registerDispatchTool()
	s.registerRepoTools()
	s.registerDeliveryTools()
	s.registerGuide()
	// Stateless: restarts or multiple instances need no session stickiness.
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
  notes (type progress / blocker), report_progress state=ready_for_review (summary, done,
  verified, left, risks, commits; it moves the task to review), then release_task.
- Next actions: list_tasks {"view":"available","unclaimed":true}.
- Unsure where something belongs: add_to_inbox.
- Files: attachment_upload_url, then upload with curl (never send file bytes through MCP).
- If a tool fails, returns something odd, or a tool or field you need is missing,
  report it with send_feedback (bug / missing / confusing / idea).
- "not found" can also mean the task is outside the areas your token may see.`
