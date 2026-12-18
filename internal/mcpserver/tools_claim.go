// Package mcpserver — tools_claim.go implements claim_task / release_task,
// the lease agents take so two of them never work on the same task.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// ClaimIn is the claim_task input.
type ClaimIn struct {
	TaskKey    string `json:"task_key" jsonschema:"task key such as HERO-12"`
	TTLMinutes int    `json:"ttl_minutes,omitempty" jsonschema:"lease length in minutes, default 30, max 1440"`
	SessionID  string `json:"session_id,omitempty" jsonschema:"your own Claude Code session id (as in the iamhero messages you get); the task is then linked to your session even when the hook is silent, so the owner's later comments reach you"`
}

// ReleaseIn is the release_task input.
type ReleaseIn struct {
	TaskKey   string `json:"task_key" jsonschema:"task key such as HERO-12"`
	SessionID string `json:"session_id,omitempty" jsonschema:"your own Claude Code session id; ends the link claim_task made"`
}

func (s *Server) claimTask(ctx context.Context, _ *mcp.CallToolRequest, in ClaimIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	sid, err := cleanSessionID(in.SessionID)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if _, err := s.cfg.Tasks.Claim(ctx, t.ID.Hex(), time.Duration(in.TTLMinutes)*time.Minute); err != nil {
		return nil, TaskOut{}, err
	}
	s.bindSession(ctx, sid, t)
	s.startOnClaim(ctx, t)
	return s.taskOut(ctx, t.Key)
}

// startOnClaim moves a claimed to-do task to in_progress (HERO-130): an
// agent that took a task is working on it, and one that forgot update_task
// left it looking untouched. Only from todo, and only where the project's
// workflow allows todo → in_progress; otherwise the status stays as it is.
// A failure does not fail the claim (it is logged).
func (s *Server) startOnClaim(ctx context.Context, t *taskmodel.Task) {
	if t.Status != taskmodel.StatusTodo {
		return
	}
	st := taskmodel.StatusInProgress
	if _, err := s.cfg.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{Status: &st}); err != nil {
		s.cfg.Logger.Debug("claim: task left in todo", zap.String("task", t.Key), zap.Error(err))
	}
}

func (s *Server) releaseTask(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	sid, err := cleanSessionID(in.SessionID)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if _, err := s.cfg.Tasks.Release(ctx, t.ID.Hex()); err != nil {
		return nil, TaskOut{}, err
	}
	s.unbindSession(ctx, sid, t)
	return s.taskOut(ctx, t.Key)
}
