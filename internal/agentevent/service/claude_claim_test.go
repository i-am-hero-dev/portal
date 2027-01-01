package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Claude Code claims under the name of its MCP calls, not under its session
// id; the session row knows those names.
const claudeName = "tok#7-100-5"

// claudeActions is the stuck holder of DEMO-1, with a claim of that actor id.
func claudeActions(t *testing.T, claimActor string) (*StuckActions, *actionStore, *fakeMsgs, *fakeTasks) {
	t.Helper()
	a, st, msgs, tasks := newActions(t, func(s *model.Session) { s.MCPCallers = []string{claudeName} })
	tasks.task.Claim.ActorID = claimActor
	return a, st, msgs, tasks
}

func TestStuckActions_ClaudeSessionIsNudgedAndReleased(t *testing.T) {
	for name, claim := range map[string]string{"its name": claudeName, "its name before the plugin update": "tok#7-100"} {
		a, st, msgs, tasks := claudeActions(t, claim)
		require.NoError(t, a.Nudge(context.Background(), "s1", "DEMO-1"), name)
		assert.Len(t, msgs.sent, 1, name)
		require.NoError(t, a.ReleaseTask(context.Background(), "s1", "DEMO-1"), name)
		assert.Len(t, tasks.released, 1, name)
		assert.True(t, st.unbound, name)
	}
}

func TestStuckActions_ClaimOfAnotherClaudeSessionIsLeft(t *testing.T) {
	a, st, msgs, tasks := claudeActions(t, "tok#7-200-6")
	require.ErrorContains(t, a.Nudge(context.Background(), "s1", "DEMO-1"), "does not hold the claim")
	require.ErrorContains(t, a.ReleaseTask(context.Background(), "s1", "DEMO-1"), "does not hold the claim")
	assert.Empty(t, msgs.sent)
	assert.Empty(t, tasks.released)
	assert.False(t, st.unbound)
}

// A question asked without session_id is the holder's: it waits, so it is not
// nudged.
func TestStuckActions_ClaudeSessionThatAskedIsNotNudged(t *testing.T) {
	a, _, msgs, tasks := claudeActions(t, claudeName)
	tasks.task.Questions = []taskmodel.Question{{ID: "Q1", Text: "which one?"}}
	require.ErrorContains(t, a.Nudge(context.Background(), "s1", "DEMO-1"), "waiting for your answer")
	assert.Empty(t, msgs.sent)
}

func TestClaudeSession_StuckAndWaiting(t *testing.T) {
	for name, tc := range map[string]struct {
		hold  taskmodel.Hold
		want  model.Estimate
		opens int
	}{
		"holds the task and is silent":   {taskmodel.Hold{ClaimActor: claudeName}, model.EstimateStuck, 1},
		"asked without session_id":       {taskmodel.Hold{ClaimActor: claudeName, QuestionSessions: []string{""}}, model.EstimateWaiting, 0},
		"another session holds it":       {taskmodel.Hold{ClaimActor: "tok#7-200-6"}, model.EstimateIdle, 0},
		"another session holds and asks": {taskmodel.Hold{ClaimActor: "tok#7-200-6", QuestionSessions: []string{""}}, model.EstimateIdle, 0},
	} {
		s := holder(40 * time.Minute)
		s.MCPCallers = []string{claudeName}
		holds := fakeHolds{*s.TaskID: tc.hold}
		assert.Equal(t, tc.want, listWith(t, holds, s)[0].Estimate, name)

		push := &recordingPush{devices: 1}
		res, err := newHoldWatchdog(t, &fakeStalls{sessions: []model.Session{s}}, push, holds).Sweep(context.Background())
		require.NoError(t, err, name)
		assert.Equal(t, tc.opens, res.Opened, name)
	}
}
