package runnercli

import (
	"context"

	"go.uber.org/zap"

	"github.com/i-am-hero-dev/agents/providers/claude/client"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// refuseDanger ends a run that asks for danger mode where there is no sandbox.
// The hub checks the same before it queues one; this machine does not rely on
// that, and never starts the run with approvals instead.
func (l *Loop) refuseDanger(ctx context.Context, r *proto.Run) bool {
	if !r.Danger {
		return false
	}
	why := model.DangerBlock(r.Mode, r.Pipeline)
	if why == "" {
		return false
	}
	l.Log.Warn("refusing danger mode", zap.String("run", r.ID), zap.String("why", why))
	l.reportNotStarted(proto.WithLeaseEpoch(ctx, r.LeaseEpoch), r.ID, "not started: "+why, true)
	return true
}

// permissionMode is Claude's mode for a hosted session: its requests reach a
// person, so they are asked unless the run is in danger mode.
func permissionMode(r *proto.Run) string {
	if r.Danger {
		return "bypassPermissions"
	}
	return "default"
}

// setPermissions applies the run's mode to a hosted session. In danger mode
// the question tool goes too: nobody is there to answer, so the agent decides
// by itself.
func setPermissions(cfg *client.SessionConfig, r *proto.Run) {
	cfg.PermissionMode = permissionMode(r)
	if r.Orchestrator {
		// Its token is its limit. It gets no tool but iamhero's, so there is
		// nothing to approve and no modal question: it never waits for a person.
		cfg.ExtraArgs = append(cfg.ExtraArgs, "--tools", "", "--allowedTools", "mcp__iamhero")
		return
	}
	if r.ReviewModel != "" {
		cfg.PermissionMode = "default" // danger mode is for work, this only reads
		// What it runs stays in its sandbox, on clones of its own, and its token only
		// gives the verdict: nothing is left to ask a person, who may not be there.
		cfg.ExtraArgs = append(cfg.ExtraArgs, "--tools", reviewTools, "--allowedTools", reviewTools+",mcp__iamhero")
		return
	}
	if r.Danger {
		cfg.ExtraArgs = append(cfg.ExtraArgs, "--disallowedTools", model.QuestionTool)
	}
}

// skipPermissions is the mode of a standard pipeline's agent. It is not danger
// mode: a headless agent has nobody to ask and works only in the sandbox,
// which is its guard (model.SandboxAllowed).
func (a *AgentRun) skipPermissions() bool {
	return model.SandboxAllowed(a.Run.Mode, a.Run.Pipeline)
}
