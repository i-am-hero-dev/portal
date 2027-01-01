package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A hosted round without an answer starts a run that is told what to do, each comment apart.
func TestWake_AnUnansweredDecision(t *testing.T) {
	s := newWakes(t)
	s.skip += time.Minute
	for _, c := range []struct {
		comment string
		spent   bool
	}{{"0000000000000000000000a1", false}, {"0000000000000000000000a2", true}} {
		s.happen(model.Event{Kind: model.EventUnanswered, TaskKey: "DEMO-2", Detail: c.comment, Spent: c.spent, Status: taskmodel.StatusTodo})
	}
	s.next()
	require.Len(t, s.texts, 2)
	woke := s.woke()
	assert.Contains(t, woke, "DEMO-2 got no answer to the decision in comment 0000000000000000000000a1")
	assert.Contains(t, woke, "start_review with kind decision and this comment_id")
	assert.Contains(t, woke, "comment 0000000000000000000000a2: its hosted round ended without one. No other hosted round starts")
	assert.Contains(t, woke, "send_session_message that names this comment id")
	assert.Contains(t, woke, "refused because the comment is answered or a session is on it already, send nothing")
}

// A hold can turn the sides after the round: then no hosted Codex may answer.
func TestWake_AnUnansweredDecisionOfClaude(t *testing.T) {
	s := newWakes(t)
	s.skip += time.Minute
	s.happen(model.Event{Kind: model.EventUnanswered, TaskKey: "DEMO-2", Detail: "0000000000000000000000a1", OfClaude: true, Status: taskmodel.StatusTodo})
	s.next()
	woke := s.woke()
	assert.Contains(t, woke, "Claude has to answer it: send an open Claude Code session a send_session_message that names this comment id")
	assert.NotContains(t, woke, "start_review with kind decision")
}
