// Package mcpserver — tools_sessions.go: read-only access to the Claude Code
// session transcripts recorded by the Stop hook (internal/agentevent). They
// are NEW tools on purpose: adding fields to get_task would change an output
// schema that connected clients have cached.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/agentevent/model"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// Caps that keep one answer small: a transcript turn can be 16 KB.
const (
	sessionTextMax  = 2000
	sessionInputMax = 500
	sessionDefLimit = 30
	sessionMaxLimit = 100
)

// ListTaskSessionsIn is the list_task_sessions input.
type ListTaskSessionsIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
}

// SessionView is one session that worked on a task.
type SessionView struct {
	SessionID string `json:"session_id"`
	Machine   string `json:"machine,omitempty"`
	StartedAt string `json:"started_at"`
	LastAt    string `json:"last_at"`
	// Turns counts the turns inside this task's part of the session;
	// TotalTurns counts the whole session.
	Turns      int `json:"turns"`
	TotalTurns int `json:"total_turns"`
	// State is active, paused or idle, like agent_activity.state.
	State string `json:"state"`
}

// ListTaskSessionsOut lists the sessions of a task, newest first.
type ListTaskSessionsOut struct {
	TaskKey  string        `json:"task_key"`
	Sessions []SessionView `json:"sessions"`
}

// GetSessionTranscriptIn is the get_session_transcript input.
type GetSessionTranscriptIn struct {
	SessionID string `json:"session_id" jsonschema:"session id from list_task_sessions"`
	TaskKey   string `json:"task_key,omitempty" jsonschema:"only the turns made while the session worked on this task; omit for the whole session"`
	Offset    int    `json:"offset,omitempty" jsonschema:"index of the first turn, from next_offset of the previous page"`
	Limit     int    `json:"limit,omitempty" jsonschema:"turns per page, default 30, max 100"`
}

// TurnView is one turn. Long text is cut (see text_truncated).
type TurnView struct {
	At            string `json:"at"`
	Role          string `json:"role" jsonschema:"user, assistant or tool"`
	Text          string `json:"text,omitempty"`
	Tool          string `json:"tool,omitempty"`
	Input         string `json:"input,omitempty" jsonschema:"tool call parameters as JSON"`
	Sidechain     bool   `json:"subagent,omitempty"`
	Error         bool   `json:"error,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitempty"`
}

// GetSessionTranscriptOut is one page of a transcript.
type GetSessionTranscriptOut struct {
	SessionID  string     `json:"session_id"`
	Total      int        `json:"total"`
	Offset     int        `json:"offset"`
	NextOffset int        `json:"next_offset,omitempty"`
	Turns      []TurnView `json:"turns"`
}

func (s *Server) registerSessionTools() {
	if s.cfg.Transcripts == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "list_task_sessions",
		Description: "List the Claude Code sessions that worked on a task (needs the iamhero hook on that computer): id, machine, start, last turn, turns, state. " +
			"Use it to see who worked on a task before and read what they did with get_session_transcript. Example: {\"task_key\":\"HERO-12\"}.",
		Annotations: readOnly,
	}, s.listTaskSessions)
	addTool(s.mcp, &mcp.Tool{
		Name: "get_session_transcript",
		Description: "Read a session's transcript: the person's prompts, the agent's answers and tool calls with their parameters (tool output is not recorded; secrets are redacted). " +
			"With task_key only the turns made while the session worked on that task. Long text is cut to 2000 characters. Page with next_offset. " +
			"Example: {\"session_id\":\"...\",\"task_key\":\"HERO-12\",\"limit\":30}.",
		Annotations: readOnly,
	}, s.getSessionTranscript)
}

func (s *Server) listTaskSessions(ctx context.Context, _ *mcp.CallToolRequest, in ListTaskSessionsIn) (*mcp.CallToolResult, ListTaskSessionsOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, ListTaskSessionsOut{}, err
	}
	// GetByKey applies tenant and area scope: a task outside them is not found.
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, ListTaskSessionsOut{}, err
	}
	list, err := s.cfg.Transcripts.SessionsForTask(ctx, t.ID)
	if err != nil {
		return nil, ListTaskSessionsOut{}, err
	}
	out := ListTaskSessionsOut{TaskKey: t.Key, Sessions: []SessionView{}}
	for i := range list {
		x := &list[i]
		if x.NoTranscript {
			continue // the tool lists sessions that have a transcript to read
		}
		out.Sessions = append(out.Sessions, SessionView{
			SessionID: x.SessionID, Machine: x.Machine,
			StartedAt: x.StartedAt.UTC().Format(time.RFC3339), LastAt: x.LastAt.UTC().Format(time.RFC3339),
			Turns: x.Turns, TotalTurns: x.TotalTurns, State: string(x.State),
		})
	}
	return nil, out, nil
}

func (s *Server) getSessionTranscript(ctx context.Context, _ *mcp.CallToolRequest, in GetSessionTranscriptIn) (*mcp.CallToolResult, GetSessionTranscriptOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, GetSessionTranscriptOut{}, err
	}
	if in.SessionID == "" {
		return nil, GetSessionTranscriptOut{}, errx.Validation("session_id is required")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = sessionDefLimit
	}
	// The service resolves task_key with tenant and area scope and refuses a
	// session none of whose tasks the token can see.
	page, err := s.cfg.Transcripts.Turns(ctx, &model.TurnsQuery{
		SessionID: in.SessionID, TaskKey: in.TaskKey, Offset: in.Offset, Limit: min(limit, sessionMaxLimit),
	})
	if err != nil {
		return nil, GetSessionTranscriptOut{}, err
	}
	out := GetSessionTranscriptOut{SessionID: in.SessionID, Total: page.Total, Offset: page.Offset, NextOffset: page.Next, Turns: []TurnView{}}
	for i := range page.Turns {
		out.Turns = append(out.Turns, turnView(&page.Turns[i]))
	}
	return nil, out, nil
}

func turnView(t *model.Turn) TurnView {
	text, cutText := cutRunes(t.Text, sessionTextMax)
	input, cutInput := cutRunes(t.Input, sessionInputMax)
	return TurnView{
		At: t.At.UTC().Format(time.RFC3339), Role: t.Role, Text: text, Tool: model.ShortTool(t.Tool), Input: input,
		Sidechain: t.Sidechain, Error: t.Error, TextTruncated: cutText || cutInput,
	}
}

// cutRunes cuts s to n runes and reports whether it did.
func cutRunes(s string, n int) (string, bool) {
	if r := []rune(s); len(r) > n {
		return string(r[:n]), true
	}
	return s, false
}
