// Package mcpserver — tools_dispatch.go: dispatch_to_sessions hands one
// plain-words instruction to the Haiku dispatcher, which picks the sessions
// and queues the messages (internal/dispatch).
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/dispatch"
)

// Dispatcher runs one instruction through the model.
type Dispatcher interface {
	Dispatch(ctx context.Context, instruction string) (*dispatch.Result, error)
}

// DispatchIn is the dispatch_to_sessions input.
type DispatchIn struct {
	Instruction string `json:"instruction" jsonschema:"what to tell which sessions, in plain words"`
}

// DispatchSentView is one message the dispatcher queued.
type DispatchSentView struct {
	SessionID string `json:"session_id"`
	Machine   string `json:"machine,omitempty"`
	TaskKey   string `json:"task_key,omitempty"`
	Text      string `json:"text"`
}

// DispatchOut is the dispatcher's answer and what it sent.
type DispatchOut struct {
	Reply string             `json:"reply"`
	Sent  []DispatchSentView `json:"sent"`
}

func (s *Server) registerDispatchTool() {
	if s.cfg.Dispatcher == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "dispatch_to_sessions",
		Description: "Tell your Claude Code sessions something in plain words; a small model (Claude Haiku) picks the matching sessions and queues the messages. " +
			"Returns what was sent to whom. Example: {\"instruction\":\"tell whoever works on HERO-2 to run the tests\"}.",
	}, s.dispatchToSessions)
}

func (s *Server) dispatchToSessions(ctx context.Context, _ *mcp.CallToolRequest, in DispatchIn) (*mcp.CallToolResult, DispatchOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, DispatchOut{}, err
	}
	res, err := s.cfg.Dispatcher.Dispatch(ctx, in.Instruction)
	if err != nil {
		return nil, DispatchOut{}, err
	}
	out := DispatchOut{Reply: res.Reply, Sent: make([]DispatchSentView, 0, len(res.Sent))}
	for _, x := range res.Sent {
		out.Sent = append(out.Sent, DispatchSentView{SessionID: x.SessionID, Machine: x.Machine, TaskKey: x.TaskKey, Text: x.Text})
	}
	return nil, out, nil
}
