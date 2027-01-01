package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A run gives a silent session nothing: nothing is recorded or sent, and the refusal names
// the silence and the free sessions that are not silent themselves.
func TestMCP_AssignTask_ASilentSessionGetsNothingFromARun(t *testing.T) {
	h, who := runRig(t)
	h.open = append(h.open, h.openSession("s-codex-2", "second"))
	listed := []string{"s-codex", "s-codex-2", "s-busy"}
	who.EXPECT().TaskSessions(mock.Anything, h.project.ID).Return(listed, nil)
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	h.withOrchestrators(who)
	since := time.Date(2026, 12, 1, 11, 29, 0, 0, time.UTC)
	silence := &orchestrator.Silence{Since: since, TaskKey: "OPS-7"}
	who.EXPECT().Silent(mock.Anything, "s-codex").Return(silence, nil).Times(2)
	who.EXPECT().SilentOf(mock.Anything, []string{"s-codex-2", "s-busy"}).
		Return(map[string]*orchestrator.Silence{"s-busy": {Since: since}}, nil).Once() // once for all of them
	who.EXPECT().FreeSessions(mock.Anything, h.project.ID, listed).Return([]orchestrator.Session{
		{ID: "s-codex-2", Name: "second"}, {ID: "s-busy", Name: "hung"},
	}, nil).Once()
	to := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"}

	text := h.refused("assign_task", to)
	assert.Contains(t, text, "no activity since 2026-12-01T11:29:00Z and OPS-7 ended as silent there")
	assert.Contains(t, text, `Listed sessions that are free: s-codex-2 "second".`)
	assert.NotContains(t, text, "hung")

	h.as = ownerKey(h.orchestratorToken().Scopes) // a person decides for themself
	h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex" })
	h.sends("s-codex", nil, "yours")
	h.must("assign_task", to)

	h.work.Assignment, h.as = nil, asToken(h.orchestratorToken())
	who.EXPECT().Silent(mock.Anything, "s-codex").Unset()
	who.EXPECT().Silent(mock.Anything, "s-codex").Return(nil, nil).Once() // it made a tool call
	h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex" })
	h.sends("s-codex", nil, "yours")
	h.must("assign_task", to)
}

// The author of a back that is silent does not hold it against the other sessions.
func TestMCP_AssignTask_ABackLeavesASilentAuthor(t *testing.T) {
	h, who := runRig(t)
	h.open = append(h.open, h.openSession("s-codex-2", "second"))
	who.EXPECT().TaskSessions(mock.Anything, h.project.ID).Return([]string{"s-codex", "s-codex-2"}, nil)
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(&orchmodel.Back{SessionID: "s-codex", State: orchmodel.AuthorFree}, nil)
	who.EXPECT().Silent(mock.Anything, "s-codex-2").Return(nil, nil)
	who.EXPECT().Silent(mock.Anything, "s-codex").Return(&orchestrator.Silence{TaskKey: "OPS-7"}, nil)
	who.EXPECT().CanTake(mock.Anything, mock.Anything, "s-codex-2").Return(true, nil)
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil)
	h.withOrchestrators(who)
	h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex-2" })
	h.sends("s-codex-2", nil, "yours")
	h.must("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex-2", "text": "yours"})
}

// A run cannot get round the gate by taking the work back and handing it over again.
func TestMCP_AssignTask_AWithdrawalDoesNotOpenTheGate(t *testing.T) {
	h, who := runRig(t)
	who.EXPECT().TaskSessions(mock.Anything, h.project.ID).Return([]string{"s-codex"}, nil)
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().MayWithdraw(mock.Anything, mock.Anything).Return(nil).Once()
	h.hands.EXPECT().Withdraw(mock.Anything, mock.Anything, "s-codex").Return(nil).Once()
	h.withOrchestrators(who)
	h.work.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s-codex", ExpiresAt: utc.Now().Add(time.Hour)}
	h.must("unassign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex"})
	h.work.Assignment = nil

	// Its turn hangs: no end of an assignment says so, only its last event.
	who.EXPECT().Silent(mock.Anything, "s-codex").Return(&orchestrator.Silence{Since: utc.Now().Add(-time.Hour)}, nil).Once()
	who.EXPECT().FreeSessions(mock.Anything, h.project.ID, []string{"s-codex"}).Return(nil, nil).Once()
	to := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"}
	text := h.refused("assign_task", to)
	assert.Contains(t, text, "its turn has not ended")
	assert.Contains(t, text, "No listed session is free now.")

	who.EXPECT().Silent(mock.Anything, "s-codex").Return(nil, nil).Once() // it made a tool call
	h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex" })
	h.sends("s-codex", nil, "yours")
	h.must("assign_task", to)
}
