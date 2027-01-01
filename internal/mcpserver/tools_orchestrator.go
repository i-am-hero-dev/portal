// Package mcpserver — tools_orchestrator.go: the settings of a project's
// orchestrator, for the session the owner manages the project with.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const (
	toolOrchestratorSettings = "orchestrator_settings"
	toolUpdateOrchestrator   = "update_orchestrator"
	// shownChanges is how many changes of the settings an answer has.
	shownChanges = 5
	useNone      = "none"
)

// Orchestrators reads and changes the orchestrator of a project;
// *orchestrator/service.Service satisfies it.
type Orchestrators interface {
	State(ctx context.Context, projectID bson.ObjectID) (*orchestrator.State, error)
	OpenSessions(ctx context.Context, projectID bson.ObjectID) ([]orchestrator.Session, error)
	TaskSessions(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	ReviewSessions(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	FreeSessions(ctx context.Context, projectID bson.ObjectID, ids []string) ([]orchestrator.Session, error)
	Back(ctx context.Context, t *taskmodel.Task) (*orchmodel.Back, error)
	BackAmong(ctx context.Context, t *taskmodel.Task, listed []string) (*orchmodel.Back, error)
	CriticalStep(ctx context.Context, projectID bson.ObjectID) (*orchestrator.CriticalStep, error)
	CanTake(ctx context.Context, t *taskmodel.Task, sessionID string) (bool, error)
	MayWithdraw(ctx context.Context, t *taskmodel.Task) error
	RunsSince(ctx context.Context, projectID bson.ObjectID, since time.Time, before orchestrator.RunCursor, limit int) (page []orchestrator.LoggedRun, older bool, err error)
	RunCalls(ctx context.Context, projectID, runID bson.ObjectID, skip, limit int) (run *orchestrator.LoggedRun, calls []orchmodel.ToolUse, all int, whole bool, err error)
	Manage(ctx context.Context, projectID bson.ObjectID, p *orchestrator.Patch) ([]string, error)
	RequestWork(ctx context.Context, sessionID string, slots int) (*orchestrator.Asked, error)
	Silent(ctx context.Context, sessionID string) (*orchestrator.Silence, error)
	MayStartNew(ctx context.Context, t *taskmodel.Task) error
	MayStartNewUnlisted(ctx context.Context, t *taskmodel.Task) error
	SilentOf(ctx context.Context, sessionIDs []string) (map[string]*orchestrator.Silence, error)
	AtWork(ctx context.Context, sessions []string, handed []bson.ObjectID) (map[string]bool, error)
	Tell(ctx context.Context, l *orchestrator.Letter) (*orchestrator.Posted, error)
	TakesLetters(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// OrchestratorIn is the orchestrator_settings input.
type OrchestratorIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
}

// OrchestratorSessionIn says what a session is for.
type OrchestratorSessionIn struct {
	SessionID string `json:"session_id" jsonschema:"the whole id, from orchestrator_settings"`
	Use       string `json:"use" jsonschema:"tasks (it gets tasks), reviews (it only reviews) or none (not used)"`
}

// UpdateOrchestratorIn is the update_orchestrator input.
type UpdateOrchestratorIn struct {
	ProjectKey string                  `json:"project_key" jsonschema:"project key such as HERO"`
	On         *bool                   `json:"on,omitempty" jsonschema:"turn it on (needs a goal and a daily limit) or off"`
	Paused     *bool                   `json:"paused,omitempty" jsonschema:"true: no new run starts, live ones finish; false: resume"`
	Goal       *string                 `json:"goal,omitempty" jsonschema:"key of the task it works towards, of this project"`
	Executors  *int                    `json:"executors,omitempty" jsonschema:"how many runs it started may be live at once, 1 to 10"`
	Heartbeat  *int                    `json:"heartbeat_minutes,omitempty" jsonschema:"longest time without a look at what stands still, 1 to 1440"`
	DailyUSD   *float64                `json:"daily_usd,omitempty" jsonschema:"the daily limit; it can only be lowered here"`
	ReviewUSD  *float64                `json:"reviews_daily_usd,omitempty" jsonschema:"the daily limit of the hosted reviews, when they have one of their own; it can only be lowered here"`
	Sessions   []OrchestratorSessionIn `json:"sessions,omitempty" jsonschema:"only the sessions whose use changes; the others stay"`
	SessionID  string                  `json:"session_id" jsonschema:"your own session id (Claude Code: as in the iamhero messages you get; Codex: codex- and $CODEX_THREAD_ID; Pi: pi- and the session id), for the log on the project page"`
}

// OrchestratorSession is an open session of the project, or one that is chosen.
type OrchestratorSession struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name,omitempty"`
	Machine   string `json:"machine,omitempty"`
	Use       string `json:"use"`             // tasks, reviews or none
	Ended     bool   `json:"ended,omitempty"` // chosen, but not open in this project any more
	NotUsed   string `json:"not_used,omitempty" jsonschema:"why the session is never used"`
	GoneSince string `json:"gone_since,omitempty" jsonschema:"when a session that shows no sign of life was last seen; it gets no work"`
}

// OrchestratorChange is one change of the settings.
type OrchestratorChange struct {
	At        string   `json:"at"`
	By        string   `json:"by"`
	SessionID string   `json:"session_id,omitempty"`
	What      []string `json:"what"`
}

// OrchestratorOut are the settings now.
type OrchestratorOut struct {
	ProjectKey    string  `json:"project_key"`
	On            bool    `json:"on"`
	Paused        bool    `json:"paused"`
	Status        string  `json:"status"` // off, waiting, running, paused or stopped: day budget
	Goal          string  `json:"goal,omitempty"`
	HandOut       string  `json:"hand_out,omitempty"` // tasks nobody has: goal, off; absent is all
	Executors     int     `json:"executors"`
	LiveExecutors int     `json:"live_executors"`
	Heartbeat     int     `json:"heartbeat_minutes"`
	DailyUSD      float64 `json:"daily_usd"`
	SpentTodayUSD float64 `json:"spent_today_usd"` // since 00:00 UTC, the reviews included
	// ReviewsDailyUSD is there when the reviews have a limit of their own: then
	// they do not count towards DailyUSD.
	ReviewsDailyUSD *float64 `json:"reviews_daily_usd,omitempty"`
	SpentReviewsUSD float64  `json:"spent_reviews_usd"`
	ReviewsStopped  bool     `json:"reviews_stopped,omitempty"` // their limit is used up
	// SpentAtLeast: some of the work has no known price, so more was spent.
	SpentAtLeast bool                  `json:"spent_at_least,omitempty"`
	NotStarted   string                `json:"not_started,omitempty"` // why the last wake-up started no run
	Sessions     []OrchestratorSession `json:"sessions"`
	Changes      []OrchestratorChange  `json:"changes,omitempty"` // the newest first
	SettingsURL  string                `json:"settings_url"`
}

// UpdateOrchestratorOut is what changed and the settings after it.
type UpdateOrchestratorOut struct {
	Changed  []string        `json:"changed"`
	Note     string          `json:"note"`
	Settings OrchestratorOut `json:"settings"`
}

// WithOrchestrators offers the settings of the orchestrators.
func (s *Server) WithOrchestrators(o Orchestrators) *Server {
	s.orchestrators = o
	addTool(s.mcp, &mcp.Tool{
		Name: toolOrchestratorSettings, Annotations: readOnly,
		Description: "The settings of a project's orchestrator: on, paused, goal, live executors, heartbeat, the daily limits of the orchestrator and of the reviews and what was spent today, each open session with its use, and the newest changes. Only for a key of the project manager. Example: {\"project_key\":\"HERO\"}.",
	}, s.orchestratorSettings)
	addTool(s.mcp, &mcp.Tool{
		Name: toolUpdateOrchestrator,
		Description: "Change settings of a project's orchestrator; what you leave out stays. The daily limits can only be lowered, the owner raises them on the site. The change goes into the log on the project page with your key and session. Write it into the WAL as well, with the reason. Only for a key of the project manager. " +
			"Example: {\"project_key\":\"HERO\",\"executors\":4,\"sessions\":[{\"session_id\":\"<id>\",\"use\":\"reviews\"}],\"session_id\":\"<your id>\"}.",
	}, s.updateOrchestrator)
	s.registerOrchestratorRuns()
	s.registerRequestWork()
	return s
}

// managedProject finds the project for a key that may manage its orchestrator.
func (s *Server) managedProject(ctx context.Context, key, what string) (id bson.ObjectID, canonical string, err error) {
	if err = requireOwnerTokenFor(ctx, what); err != nil {
		return id, "", err
	}
	if err = requireScope(ctx, tokenmodel.ScopeOrchestratorManage); err != nil {
		return id, "", errx.Forbidden(err.Error() + ". The owner makes a key for the role Project manager under Settings, API tokens")
	}
	hex, canonical, err := s.projectIDByKey(ctx, key)
	if err != nil {
		return id, "", err
	}
	id, err = bson.ObjectIDFromHex(hex)
	return id, canonical, err
}

func (s *Server) orchestratorSettings(ctx context.Context, _ *mcp.CallToolRequest, in OrchestratorIn) (*mcp.CallToolResult, OrchestratorOut, error) {
	id, key, err := s.managedProject(ctx, in.ProjectKey, "read the orchestrator settings")
	if err != nil {
		return nil, OrchestratorOut{}, err
	}
	out, err := s.orchestratorOut(ctx, id, key)
	return nil, out, err
}

func (s *Server) updateOrchestrator(ctx context.Context, _ *mcp.CallToolRequest, in UpdateOrchestratorIn) (*mcp.CallToolResult, UpdateOrchestratorOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	id, key, err := s.managedProject(ctx, in.ProjectKey, "change the orchestrator settings")
	if err != nil {
		return nil, UpdateOrchestratorOut{}, err
	}
	p := &orchestrator.Patch{On: in.On, Paused: in.Paused, Goal: in.Goal, Executors: in.Executors, Heartbeat: in.Heartbeat, DailyUSD: in.DailyUSD, ReviewUSD: in.ReviewUSD}
	if p.Session, err = s.changingSession(ctx, in.SessionID); err != nil {
		return nil, UpdateOrchestratorOut{}, err
	}
	for _, u := range in.Sessions {
		switch u.Use {
		case orchmodel.UseTasks, orchmodel.UseReviews:
		case useNone:
			u.Use = ""
		default:
			return nil, UpdateOrchestratorOut{}, errx.Validation("use must be tasks, reviews or none")
		}
		p.Uses = append(p.Uses, orchestrator.SessionUse{ID: u.SessionID, Use: u.Use})
	}
	changed, err := s.orchestrators.Manage(ctx, id, p)
	if err != nil {
		return nil, UpdateOrchestratorOut{}, err
	}
	out := UpdateOrchestratorOut{Changed: changed, Note: "Saved, and in the log on the project page. Now write a wal_append entry (kind DECISION): what you changed and why."}
	if len(changed) == 0 {
		out.Changed, out.Note = []string{}, "Nothing changed: the settings were like that already."
	}
	if out.Settings, err = s.orchestratorOut(ctx, id, key); err != nil {
		return nil, UpdateOrchestratorOut{}, errx.Conflict("the change is saved, but the settings could not be read: call orchestrator_settings").Wrap(err)
	}
	return nil, out, nil
}

func (s *Server) orchestratorOut(ctx context.Context, id bson.ObjectID, key string) (OrchestratorOut, error) {
	st, err := s.orchestrators.State(ctx, id)
	if err != nil {
		return OrchestratorOut{}, err
	}
	open, err := s.orchestrators.OpenSessions(ctx, id)
	if err != nil {
		return OrchestratorOut{}, err
	}
	set := st.Settings
	out := OrchestratorOut{
		ProjectKey: key, On: set.On, Paused: set.Paused, Status: string(st.Status), Goal: set.Goal, HandOut: set.HandOut, Executors: set.Executors, LiveExecutors: st.Executors,
		Heartbeat: set.Heartbeat, DailyUSD: set.DailyUSD, SpentTodayUSD: st.Today.USD, ReviewsDailyUSD: set.ReviewUSD, SpentReviewsUSD: st.Reviews.USD, SpentAtLeast: st.Today.UnpricedTokens > 0 || st.Today.UnpricedRuns > 0,
		NotStarted: set.NotStarted, Sessions: []OrchestratorSession{}, SettingsURL: s.cfg.BaseURL + "/projects/" + id.Hex() + "/settings/orchestrator",
	}
	if b := st.ReviewBudget(); b != nil {
		out.ReviewsStopped = set.On && b.Used()
	}
	ListedSessions(&out, set, open)
	for i := len(set.Changes) - 1; i >= 0 && len(out.Changes) < shownChanges; i-- {
		c := &set.Changes[i]
		v := OrchestratorChange{At: c.At.UTC().Format(time.RFC3339), By: c.By, SessionID: c.Session, What: c.What}
		if v.By == "" {
			v.By = "a person on the site"
		}
		out.Changes = append(out.Changes, v)
	}
	return out, nil
}
