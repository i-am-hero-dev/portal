package mcpserver

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/logctx"
)

// AgentActivityView is the liveness of the agents working on a task, as
// get_task returns it. It is derived from Claude Code hook events, so it is
// absent for a task no hooked session ever claimed.
type AgentActivityView struct {
	// State is active (event < 15 min ago), paused (15-60 min ago) or idle
	// (older, or the session stopped).
	State       string `json:"state"`
	LastEventAt string `json:"last_event_at"`
	// LastTool is the last tool the session ran, without the MCP server
	// prefix ("claim_task", not "mcp__iamhero__claim_task").
	LastTool string `json:"last_tool,omitempty"`
	Machine  string `json:"machine,omitempty"`
	Sessions int    `json:"sessions"`
}

// agentActivity looks the liveness of one task up. A failure only drops the
// field: get_task must keep working when the hook data cannot be read.
func (s *Server) agentActivity(ctx context.Context, id bson.ObjectID) *AgentActivityView {
	if s.cfg.Liveness == nil {
		return nil
	}
	m, err := s.cfg.Liveness.LivenessFor(ctx, []bson.ObjectID{id})
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("agent liveness unavailable", zap.String("taskID", id.Hex()), zap.Error(err))
		return nil
	}
	l, ok := m[id]
	if !ok {
		return nil
	}
	return activityView(l)
}

// activityView converts the domain value; split out so it is testable
// without a service.
func activityView(l model.Liveness) *AgentActivityView {
	return &AgentActivityView{
		State: string(l.State), LastEventAt: l.LastEventAt.UTC().Format(time.RFC3339),
		LastTool: model.ShortTool(l.LastTool), Machine: l.Machine, Sessions: l.Sessions,
	}
}
