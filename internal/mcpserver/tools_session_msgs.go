// Package mcpserver — tools_session_msgs.go: list the tenant's connected
// Claude Code sessions and send one of them a message. The message goes
// into the agent inbox addressed to the session and is handed over by the
// session's hook (or a push channel) the next time it can be shown.
package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SessionMessenger queues direct messages for sessions.
type SessionMessenger interface {
	// SendAs queues a message under this id: from another session, whose answer comes
	// back to it, or with fromID "" in the caller's name.
	SendAs(ctx context.Context, id bson.ObjectID, toID, fromID, text string) (*agentmsg.Message, error)
	// Recall takes back a message that nobody took yet; false: somebody has it.
	Recall(ctx context.Context, id bson.ObjectID) (bool, error)
	// GiveUp makes sure the message never arrives, stored or not; false: somebody has it.
	GiveUp(ctx context.Context, id bson.ObjectID, sessionID string) (bool, error)
	// ReplyAndForward stores a session's answer to the owner and, when the
	// session was last written to by another session, queues it for that
	// session too.
	ReplyAndForward(ctx context.Context, sessionID, text, inReplyTo string) (*agentmsg.Message, error)
	// MessageStatus returns a sent direct message and the answers that
	// were forwarded for it.
	MessageStatus(ctx context.Context, id string) (msg *agentmsg.Message, answers []agentmsg.Message, err error)
}

// ReplyToOwnerIn is the reply_to_owner input.
type ReplyToOwnerIn struct {
	SessionID string `json:"session_id" jsonschema:"your own session id, as given in the iamhero message you are answering"`
	Text      string `json:"text" jsonschema:"the answer, max 4000 characters"`
	InReplyTo string `json:"in_reply_to,omitempty" jsonschema:"the id of the message you answer (the hero-msg id at its end): a session's question is then answered back to that session"`
	TaskKey   string `json:"task_key,omitempty" jsonschema:"set it when you answer an owner's instruction that names a task (\"<KEY> owner's instruction: ...\"): the answer is then also written as a comment on that task"`
}

// ReplyToOwnerOut confirms the stored reply.
type ReplyToOwnerOut struct {
	MessageID string `json:"message_id"`
	SessionID string `json:"session_id"`
	// Status is "stored": the owner sees it on the Sessions page.
	Status string `json:"status"`
	// CommentID is the comment written on the task when task_key was given.
	CommentID string `json:"comment_id,omitempty"`
}

// ListSessionsIn is the list_sessions input: an optional filter.
type ListSessionsIn struct {
	SessionFilter
	ProjectKey   string `json:"project_key,omitempty" jsonschema:"only sessions that work in this project, by folder or repo, e.g. HERO"`
	IncludeEnded bool   `json:"include_ended,omitempty" jsonschema:"also list sessions that ended (SessionEnd); off by default since they cannot answer"`
}

// ConnectedSessionView is one session in list_sessions.
type ConnectedSessionView struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name,omitempty" jsonschema:"what the session works on: the owner's title, else the name Claude Code gave it"`
	State     string `json:"state" jsonschema:"active, paused or idle"`
	Machine   string `json:"machine,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Branch    string `json:"branch,omitempty"`
	TaskKey   string `json:"task_key,omitempty" jsonschema:"the task the session holds a claim on"`
	LastAt    string `json:"last_at"`
	// Projects are the keys of the projects the session works in.
	Projects []string `json:"projects,omitempty" jsonschema:"the projects the session works in, by its folder or repo; missing = none"`
	// PluginVersion is the iamhero plugin build the session's hook reported.
	PluginVersion string `json:"plugin_version,omitempty"`
	// Ended is true for a session that closed (SessionEnd); EndedAt is when.
	Ended   bool   `json:"ended,omitempty"`
	EndedAt string `json:"ended_at,omitempty"`
	// Orchestrator marks the hosted orchestrator of the project.
	Orchestrator bool `json:"orchestrator,omitempty" jsonschema:"the hosted orchestrator of the project; a message to it wakes it"`
}

// ListSessionsOut lists sessions, newest activity first.
type ListSessionsOut struct {
	Sessions []ConnectedSessionView `json:"sessions"`
}

func (s *Server) registerSessionMessageTools() {
	if s.cfg.Sessions == nil || s.cfg.SessionMessages == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "list_sessions",
		Description: "List the Claude Code, Codex and Pi sessions with the iamhero hook that were active in the last 7 days, newest first: id, name, state (active/paused/idle), machine, folder, branch, held task. " +
			"Ended sessions are left out unless include_ended. A hosted orchestrator of yours is listed with orchestrator true. Narrow with project_key (sessions that work in that project), machine (part of the machine name) and query (part of the name, folder, branch, task key or id). " +
			"Use it to find the session to message with send_session_message. Example: {\"project_key\":\"HERO\",\"machine\":\"laptop\"}.",
		Annotations: readOnly,
	}, s.listSessions)
	addTool(s.mcp, &mcp.Tool{
		Name: "send_session_message",
		Description: "Send a message to one session: by session_id (from list_sessions), or by to {machine, query} matching exactly one open session. " +
			"A message about a task (task_key, or a key in the text) goes only to a session that works in the task's project, and a session of one project cannot write to one of another: the refusal names the sessions that fit. " +
			"Always name the task in task_key; only a message about no task names its project in project_key instead. An orchestrator run is refused without either. " +
			"The orchestrator of a project takes messages too: by its session_id, or to {\"query\":\"orchestrator\"} with task_key or project_key; the message wakes it. " +
			"The machine's runner writes it into the session; pass from_session_id (your own id) and the answer comes back to you as a message. " +
			"Check delivery and answers with get_session_message. Example: {\"to\":{\"machine\":\"laptop\",\"query\":\"setup\"},\"from_session_id\":\"<your id>\",\"text\":\"update the plugin\"}.",
	}, s.sendSessionMessage)
	addTool(s.mcp, &mcp.Tool{
		Name: "reply_to_owner",
		Description: "Answer a message the owner sent to your session from iamhero (it arrives as a channel or cross-session message naming your session id). " +
			"The answer shows under the owner's message on the iamhero Sessions page; it is not delivered to any session. " +
			"When the message was an instruction for a task (\"<KEY> owner's instruction: ...\"), also pass task_key: the answer is then written as a comment on the task as well. " +
			"Example: {\"session_id\":\"<your session id>\",\"text\":\"tests pass, committed abc123\"}.",
	}, s.replyToOwner)
	s.registerSessionFindTools()
}

func (s *Server) replyToOwner(ctx context.Context, _ *mcp.CallToolRequest, in ReplyToOwnerIn) (*mcp.CallToolResult, ReplyToOwnerOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, ReplyToOwnerOut{}, err
	}
	m, err := s.cfg.SessionMessages.ReplyAndForward(ctx, in.SessionID, in.Text, in.InReplyTo)
	if err != nil {
		return nil, ReplyToOwnerOut{}, err
	}
	out := ReplyToOwnerOut{MessageID: m.ID.Hex(), SessionID: m.SessionID, Status: "stored"}
	if in.TaskKey == "" {
		return nil, out, nil
	}
	// The feed reply is stored; a failure below must say so, or the agent
	// would send the reply again and the owner would read it twice.
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, ReplyToOwnerOut{}, fmt.Errorf("the reply is stored on the Sessions page, but task %s was not found: %w", in.TaskKey, err)
	}
	c, err := s.cfg.Comments.CreateTyped(ctx, t.ID.Hex(), "**Reply to the owner's instruction**\n\n"+in.Text, taskmodel.CommentNote)
	if err != nil {
		return nil, ReplyToOwnerOut{}, fmt.Errorf("the reply is stored on the Sessions page, but the comment on %s failed: %w", t.Key, err)
	}
	out.CommentID = c.ID.Hex()
	return nil, out, nil
}

func (s *Server) listSessions(ctx context.Context, _ *mcp.CallToolRequest, in ListSessionsIn) (*mcp.CallToolResult, ListSessionsOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, ListSessionsOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ListSessionsOut{}, err
	}
	only := idx.byKey(strings.TrimSpace(in.ProjectKey))
	if in.ProjectKey != "" && only == nil {
		return nil, ListSessionsOut{}, errx.NotFound("project not found: " + in.ProjectKey)
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		return nil, ListSessionsOut{}, err
	}
	hosted, err := s.orchestratorViews(ctx, strings.TrimSpace(in.ProjectKey), in.SessionFilter)
	if err != nil {
		return nil, ListSessionsOut{}, err
	}
	out := ListSessionsOut{Sessions: append(make([]ConnectedSessionView, 0, len(hosted)+len(rows)), hosted...)}
	for i := range rows {
		r := &rows[i]
		if only != nil && !r.ProjectsKnown {
			return nil, ListSessionsOut{}, errx.Conflict("the project rules could not be read; try again")
		}
		if !in.matches(r, in.IncludeEnded) || (only != nil && !model.InProject(r.Projects, only.ID)) {
			continue
		}
		out.Sessions = append(out.Sessions, ConnectedSessionView{
			SessionID: r.SessionID, Name: r.DisplayName(), State: string(r.State), Machine: r.Machine, Cwd: r.Cwd,
			Branch: r.GitBranch, TaskKey: r.TaskKey, LastAt: r.LastEventAt.UTC().Format(time.RFC3339),
			PluginVersion: r.PluginVersion, Ended: r.Closed, Projects: idx.visibleKeys(r.Projects),
		})
		if r.Closed {
			out.Sessions[len(out.Sessions)-1].EndedAt = rfc3339(r.EndedAt)
		}
	}
	return nil, out, nil
}
