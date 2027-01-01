// Package mcpserver — tools_claim.go implements claim_task / release_task,
// the lease agents take so two of them never work on the same task.
package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// ClaimIn is the claim_task input.
type ClaimIn struct {
	TaskKey    string `json:"task_key" jsonschema:"task key such as HERO-12"`
	TTLMinutes int    `json:"ttl_minutes,omitempty" jsonschema:"lease length in minutes, default 30, max 1440"`
	WaitsFor   string `json:"waits_for,omitempty" jsonschema:"only while you do nothing on the task but wait: for what, such as 'CI run 12' or 'a day of logs', max 200 characters. The task stays yours and leaves you room for another one, for 24 hours without ttl_minutes. When you go on, claim it again without waits_for"`
	SessionID  string `json:"session_id,omitempty" jsonschema:"your own session id (Claude Code: as in the iamhero messages you get; Codex: codex- and $CODEX_THREAD_ID; Pi: pi- and the session id); the task is then linked to your session even when the hook is silent, so the owner's later comments reach you. For a client that does not name its session itself (Codex, Pi) it also says whose claim it is: pass the same id to renew"`
}

// ReleaseIn is the release_task input.
type ReleaseIn struct {
	TaskKey   string `json:"task_key" jsonschema:"task key such as HERO-12"`
	SessionID string `json:"session_id,omitempty" jsonschema:"your own session id, the one you gave claim_task; ends the link claim_task made"`
}

func (s *Server) claimTask(ctx context.Context, _ *mcp.CallToolRequest, in ClaimIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWork); err != nil {
		return nil, TaskOut{}, err
	}
	sid, known, err := s.ownSession(ctx, in.SessionID)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if err = s.refuseOtherSession(ctx, sid, "The task was not claimed."); err != nil {
		return nil, TaskOut{}, err
	}
	note := s.unknownSession(ctx, sid, known)
	if known {
		ctx = asSession(ctx, sid)
	}
	claimed, err := s.cfg.Tasks.ClaimWaiting(ctx, t.ID.Hex(), time.Duration(in.TTLMinutes)*time.Minute, in.WaitsFor)
	if err != nil {
		if note != "" && errors.Is(err, task.ErrTaskClaimed) {
			err = errx.Conflict(err.Error() + ". " + note)
		}
		return nil, TaskOut{}, err
	}
	s.bindSession(ctx, sid, t)
	s.startOnClaim(ctx, claimed) // read after the claim: a hold may have ended into todo meanwhile
	res, out, err := s.taskOutWithHold(ctx, t.Key)
	out.SessionNote = note
	return res, out, err
}

// startOnClaim moves a claimed todo task to in_progress, where the workflow allows it: an agent
// that took a task works on it. It writes only while that claim holds and nobody moved or
// deferred the task since. A failure is logged and does not fail the claim.
func (s *Server) startOnClaim(ctx context.Context, claimed *taskmodel.Task) {
	if claimed.WorkStatus() != taskmodel.StatusTodo || claimed.Claim == nil {
		return
	}
	st := taskmodel.StatusInProgress
	_, err := task.UpdateCompared(ctx, s.cfg.Tasks, claimed.ID.Hex(), func(cur *taskmodel.Task) (*task.UpdateInput, error) {
		held := cur.Status == taskmodel.StatusHold && claimed.Status != taskmodel.StatusHold // its end is no news
		if held || cur.MovedSince(claimed) || !sameDate(cur.DeferUntil, claimed.DeferUntil) ||
			cur.Claim == nil || cur.Claim.ActorID != claimed.Claim.ActorID || !cur.Claim.ClaimedAt.Equal(claimed.Claim.ClaimedAt) {
			return nil, nil //nolint:nilnil // something newer stands
		}
		return &task.UpdateInput{Status: &st, WhileClaimed: claimed.Claim}, nil
	})
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Debug("claim: task left in todo", zap.String("task", claimed.Key), zap.Error(err))
	}
}

func sameDate(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

func (s *Server) releaseTask(ctx context.Context, _ *mcp.CallToolRequest, in ReleaseIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWork); err != nil {
		return nil, TaskOut{}, err
	}
	sid, known, err := s.ownSession(ctx, in.SessionID)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if err = s.refuseOtherSession(ctx, sid, "The task was not released."); err != nil {
		return nil, TaskOut{}, err
	}
	// A claim taken without a session_id is the token's: released as the token,
	// it reads as the holder's own release.
	if known && t.Claim != nil && strings.Contains(t.Claim.ActorID, "#") {
		ctx = asSession(ctx, sid)
	}
	if _, err := s.cfg.Tasks.Release(ctx, t.ID.Hex()); err != nil {
		return nil, TaskOut{}, err
	}
	s.unbindSession(ctx, sid, t)
	return s.taskOut(ctx, t.Key)
}
