// Package mcpserver — tools_session_msgs.go: list the tenant's connected
// Claude Code sessions and send one of them a message. The message goes
// into the agent inbox addressed to the session and is handed over by the
// session's hook (or a push channel) the next time it can be shown.
package mcpserver

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/agentmsg"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// SessionMessenger queues direct messages for sessions.
type SessionMessenger interface {
	SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error)
	// ReplyAndForward stores a session's answer to the owner and, when the
	// session was last written to by another session, queues it for that
	// session too.
	ReplyAndForward(ctx context.Context, sessionID, text, inReplyTo string) (*agentmsg.Message, error)
	// SendFromSession queues a message from one session to another; the
	// receiver's answer comes back to the sender.
	SendFromSession(ctx context.Context, toID, fromID, text string) (*agentmsg.Message, error)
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
	IncludeEnded bool `json:"include_ended,omitempty" jsonschema:"also list sessions that ended (SessionEnd); off by default since they cannot answer"`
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
	// PluginVersion is the iamhero plugin build the session's hook reported.
	PluginVersion string `json:"plugin_version,omitempty"`
	// Ended is true for a session that closed (SessionEnd); EndedAt is when.
	Ended   bool   `json:"ended,omitempty"`
	EndedAt string `json:"ended_at,omitempty"`
}

// ListSessionsOut lists sessions, newest activity first.
type ListSessionsOut struct {
	Sessions []ConnectedSessionView `json:"sessions"`
}

// SendSessionMessageIn is the send_session_message input.
type SendSessionMessageIn struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"session id from list_sessions; or leave it out and give to"`
	// To picks the session by machine and name when the id is not known:
	// it must match exactly one open session.
	To   *SessionFilter `json:"to,omitempty" jsonschema:"instead of session_id: machine and/or query that match exactly one open session (several or none is an error listing them)"`
	Text string         `json:"text" jsonschema:"the message, max 4000 characters"`
	// FromSessionID makes it a session-to-session message: the receiver
	// is told who wrote, and its answer is queued back for this session.
	FromSessionID string `json:"from_session_id,omitempty" jsonschema:"your own session id (as in the iamhero messages you get): the receiving session's answer is then sent back to you as a message"`
}

// SendSessionMessageOut confirms the queued message.
type SendSessionMessageOut struct {
	MessageID string `json:"message_id"`
	SessionID string `json:"session_id"`
	// Status is "queued": the session sees it on its next hook call;
	// "rate_limited" when a budget refused it (nothing queued).
	Status string `json:"status"`
	// Warning is set when the session has ended: the message is queued but
	// nobody reads it until the session is resumed.
	Warning string `json:"warning,omitempty"`
	// OpenAlternatives are open sessions on the same machine with the same
	// folder or name, when the target has ended.
	OpenAlternatives []string `json:"open_alternatives,omitempty"`
	LimitedOut
}

func (s *Server) registerSessionMessageTools() {
	if s.cfg.Sessions == nil || s.cfg.SessionMessages == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "list_sessions",
		Description: "List the Claude Code, Codex and Pi sessions with the iamhero hook that were active in the last 7 days, newest first: id, name, state (active/paused/idle), machine, folder, branch, held task. " +
			"Ended sessions are left out unless include_ended. Narrow with machine (part of the machine name) and query (part of the name, folder, branch, task key or id). " +
			"Use it to find the session to message with send_session_message. Example: {\"machine\":\"laptop\",\"query\":\"PR #185\"}.",
		Annotations: readOnly,
	}, s.listSessions)
	addTool(s.mcp, &mcp.Tool{
		Name: "send_session_message",
		Description: "Send a message to one session: by session_id (from list_sessions), or by to {machine, query} matching exactly one open session. " +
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
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		return nil, ListSessionsOut{}, err
	}
	out := ListSessionsOut{Sessions: make([]ConnectedSessionView, 0, len(rows))}
	for i := range rows {
		r := &rows[i]
		if !in.matches(r, in.IncludeEnded) {
			continue
		}
		out.Sessions = append(out.Sessions, ConnectedSessionView{
			SessionID: r.SessionID, Name: r.DisplayName(), State: string(r.State), Machine: r.Machine, Cwd: r.Cwd,
			Branch: r.GitBranch, TaskKey: r.TaskKey, LastAt: r.LastEventAt.UTC().Format(time.RFC3339),
			PluginVersion: r.PluginVersion, Ended: r.Closed,
		})
		if r.Closed {
			out.Sessions[len(out.Sessions)-1].EndedAt = rfc3339(r.EndedAt)
		}
	}
	return nil, out, nil
}

func (s *Server) sendSessionMessage(ctx context.Context, _ *mcp.CallToolRequest, in SendSessionMessageIn) (*mcp.CallToolResult, SendSessionMessageOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	if in.SessionID == "" && in.To != nil {
		id, err := s.resolveSession(ctx, *in.To)
		if err != nil {
			return nil, SendSessionMessageOut{}, err
		}
		in.SessionID = id
	}
	refund, err := s.checkSendLimits(ctx, in.FromSessionID, in.SessionID)
	if res, lim, ok := limitedResult(err); ok {
		return res, SendSessionMessageOut{SessionID: in.SessionID, Status: "rate_limited", LimitedOut: lim}, nil
	}
	if err != nil {
		return nil, SendSessionMessageOut{}, err
	}
	// by "" = the caller's name, so the receiving agent sees who wrote.
	send := func() (*agentmsg.Message, error) {
		return s.cfg.SessionMessages.SendToSession(ctx, in.SessionID, in.Text, "")
	}
	if in.FromSessionID != "" {
		send = func() (*agentmsg.Message, error) {
			return s.cfg.SessionMessages.SendFromSession(ctx, in.SessionID, in.FromSessionID, in.Text)
		}
	}
	m, err := send()
	if err != nil {
		// Nothing was queued, so the attempt must not use up a budget.
		refund()
		return nil, SendSessionMessageOut{}, err
	}
	out := SendSessionMessageOut{MessageID: m.ID.Hex(), SessionID: m.SessionID, Status: "queued"}
	out.Warning, out.OpenAlternatives = s.endedWarning(ctx, m.SessionID)
	return nil, out, nil
}
