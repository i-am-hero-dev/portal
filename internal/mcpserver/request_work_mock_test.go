package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

// A request is queued only for a session that the answer, a message, can reach; then it is
// passed to the orchestrator of the project as it came.
func TestMCP_RequestWork(t *testing.T) {
	h := newHandRig(t)
	who := mocks.NewOrchestrators(t)
	h.serve(func(s *mcpserver.Server) { s.WithOrchestrators(who) })
	args := map[string]any{"session_id": "s-codex", "slots": 1}

	assert.Contains(t, h.refused("request_work", map[string]any{"session_id": "s-nobody", "slots": 1}), "does not know session s-nobody")
	h.as = func(ctx context.Context) context.Context {
		return areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}})
	}
	assert.Contains(t, h.refused("request_work", args), "limited to areas")
	h.as = nil

	reachable, long := h.open[0], utc.Now().Add(-time.Hour)
	for name, change := range map[string]func(){
		"closed":     func() { h.open[0].Closed = true },
		"out":        func() { h.open[0].DeliveryProblem = "no-socket" },
		"not served": func() { h.open[0].ChannelSeenAt = &long },
	} {
		h.open[0] = reachable
		change()
		assert.Contains(t, h.refused("request_work", args), "nothing was queued", name)
	}
	h.open[0] = reachable

	who.EXPECT().RequestWork(mock.Anything, "s-codex", 1).Return(&orchestrator.Asked{ProjectKey: "WORK", Slots: 1, At: utc.Now()}, nil).Once()
	text := h.must("request_work", args)
	assert.Contains(t, text, "comes as a message to this session")
	assert.Contains(t, text, `"project_key":"WORK"`)

	// A run of the orchestrator has no session of its own.
	h.as = func(ctx context.Context) context.Context {
		return tokenhandlers.WithToken(ctx, &apitokenmodel.Token{
			RunID: h.work.ID.Hex(), RunRole: apitokenmodel.RoleOrchestrator, ProjectID: h.project.ID.Hex(),
			Role: apitokenmodel.KeyProjectManager, Scopes: apitokenmodel.RoleScopes(apitokenmodel.KeyProjectManager),
		})
	}
	assert.Contains(t, h.refused("request_work", args), "may not call request_work")
}

// A claim says what its holder waits for, so that the orchestrator can give it more work.
func TestMCP_ClaimSaysWhatItWaitsFor(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, r.work.ID.Hex(), 10*time.Hour, "CI run 12").RunAndReturn(func(_ context.Context, _ string, ttl time.Duration, waits string) (*taskmodel.Task, error) {
		now := utc.Now()
		r.work.Claim = &taskmodel.Claim{ActorID: r.caller.ID, ActorName: r.caller.Name, ExpiresAt: now.Add(ttl), Waits: &taskmodel.ClaimWait{For: waits, At: now}}
		return r.work, nil
	}).Once()
	r.serve()
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Maybe()
	r.must("claim_task", map[string]any{"task_key": "WORK-1", "ttl_minutes": 600, "waits_for": "CI run 12"})
	assert.Contains(t, r.must("get_task", map[string]any{"task_key": "WORK-1"}), `"claim_waits_for":"CI run 12"`)
}
