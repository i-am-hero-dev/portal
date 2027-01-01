package service_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner/proto"
)

func TestReadLogs_FromTheStoredSession(t *testing.T) {
	r := newLogging(t)
	r.hosted(orchestrator.Result{Mine: true})
	r.call("get_task", map[string]any{"task_key": "DEMO-2"}, `{}`, false)
	r.call("assign_task", map[string]any{"task_key": "DEMO-2", "session_id": "gone"}, "session not found", true)
	require.NoError(t, r.read())
	assert.True(t, r.log().Open)
	require.Len(t, r.log().Steps, 1, "a live run shows what it did so far")
	assert.Equal(t, "session not found", r.log().Steps[0].Error)

	r.call("assign_task", map[string]any{"task_key": "DEMO-2", "session_id": "s1", "note": "rule 4"}, `{"assignment":{"session_name":"builder"}}`, false)
	for i := range model.MaxSteps {
		r.call("comment_task", map[string]any{"task_key": fmt.Sprintf("DEMO-%d", i+1)}, `{}`, false)
	}
	r.call("assign_task", map[string]any{"task_key": "DEMO-3"}, "too late", true)
	r.exit()
	l := r.log()
	assert.True(t, l.Known())
	assert.False(t, l.ChangedNothing())
	assert.Equal(t, []model.ToolCount{{Tool: "comment_task", Count: model.MaxSteps}, {Tool: "assign_task", Count: 3, Errors: 2}, {Tool: "get_task", Count: 1}}, l.Tools)
	require.Len(t, l.Refused, 1, "a refusal after the kept steps")
	assert.Equal(t, "too late", l.Refused[0].Error)
	require.Len(t, l.Steps, model.MaxSteps)
	assert.Equal(t, model.MaxSteps+3, l.StepCount)
	assert.Equal(t, "builder", l.Steps[1].Who)
	assert.False(t, l.Steps[1].At.IsZero())

	run, calls, all, whole, err := r.svc.RunCalls(r.ctx, r.project, r.run.RunID, 0, 100)
	require.NoError(t, err)
	assert.True(t, whole)
	assert.Equal(t, r.run.RunID, run.RunID)
	require.Len(t, calls, model.MaxSteps+4)
	assert.Len(t, calls, all)
	_, rest, all, _, err := r.svc.RunCalls(r.ctx, r.project, r.run.RunID, 2, 1)
	require.NoError(t, err)
	require.Len(t, rest, 1)
	assert.Equal(t, calls[2], rest[0])
	assert.Len(t, calls, all)
	assert.Equal(t, "get_task", calls[0].Tool)
	assert.JSONEq(t, `{"task_key":"DEMO-2"}`, calls[0].Input)
	assert.Equal(t, "session not found", calls[1].Error)
}

func TestReadLogs_NothingWasChanged(t *testing.T) {
	r := newLogging(t)
	r.call("get_task", map[string]any{"task_key": "DEMO-2"}, `{}`, false)
	r.exit()
	assert.True(t, r.log().ChangedNothing())
	assert.Zero(t, r.log().StepCount)
}

// Something may be missing: the session store says so, or a call has no answer.
func TestReadLogs_ASessionThatIsNotWhole(t *testing.T) {
	use := func(name string) agent.Event {
		return agent.Event{Kind: agent.EventToolUse, Tool: &agent.ToolCall{ID: "a", Name: name}}
	}
	for name, break1 := range map[string]func(r *logging){
		"no end": func(r *logging) { r.call("get_task", map[string]any{}, `{}`, false) },
		"a read without its answer": func(r *logging) {
			r.send(use("mcp__iamhero__get_task"), agent.Event{Kind: agent.EventExited})
			r.holds(r.published[0])
			r.whole = true
		},
		"a tool of the agent itself without its answer": func(r *logging) {
			r.send(use("Bash"), agent.Event{Kind: agent.EventExited})
			r.holds(r.published[0])
			r.whole = true
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newLogging(t)
			r.hosted(orchestrator.Result{Mine: true})
			break1(r)
			r.end()
			assert.True(t, r.log().Open, "it may still come")
			assert.False(t, r.log().ChangedNothing())
			r.skip = 6 * time.Minute
			require.NoError(t, r.read())
			l := r.log()
			assert.False(t, l.Open)
			assert.True(t, l.Partial)
			assert.False(t, l.ChangedNothing())
			_, _, _, whole, err := r.svc.RunCalls(r.ctx, r.project, r.run.RunID, 0, 100)
			require.NoError(t, err)
			assert.False(t, whole, "the calls of the run say the same as its log")
		})
	}
}

// An answer over the limit of the hub is stored cut. Whether it was a refusal is
// known all the same.
func TestReadLogs_LongAnswers(t *testing.T) {
	r := newLogging(t)
	long := strings.Repeat("x", proto.MaxSessionEventBytes)
	r.call("get_task", map[string]any{"task_key": "DEMO-1"}, long, false)
	r.call("assign_task", map[string]any{"task_key": "DEMO-2", "session_id": "s1"}, long, true)
	r.call("comment_task", map[string]any{"task_key": "DEMO-3"}, long, false)
	r.exit()
	l := r.log()
	assert.True(t, l.Known())
	require.Len(t, l.Steps, 2)
	assert.Equal(t, "assign_task", l.Steps[0].Tool)
	assert.Contains(t, l.Steps[0].Error, "xxx")
	assert.Equal(t, "comment_task", l.Steps[1].Tool)
	assert.Empty(t, l.Steps[1].Error)
}

// What the log shows of an answer is kept when the answer is too long, wherever in
// it that stands.
func TestReadLogs_FactsOfLongAnswers(t *testing.T) {
	r := newLogging(t)
	rows := strings.Repeat("row\n", 5700) // each line break takes three bytes in the event
	answer := func(v map[string]any) string {
		body, err := json.Marshal(v)
		require.NoError(t, err)
		return string(body)
	}
	r.call("create_task", map[string]any{"project_key": "DEMO", "title": "Rows", "description": rows},
		answer(map[string]any{"task": map[string]any{"description": rows, "key": "DEMO-4"}}), false)
	r.call("assign_task", map[string]any{"task_key": "DEMO-2", "session_id": "s1"},
		answer(map[string]any{"a_text": rows + rows, "assignment": map[string]any{"session_name": "builder"}}), false)
	r.call("clear_mark", map[string]any{"mark_id": "m1"},
		answer(map[string]any{"mark": map[string]any{"kind": "hold", "sha": "a1b2c3d4", "reason": "password=hunter2hunter2 " + rows + rows}}), false)
	r.exit()
	l := r.log()
	assert.True(t, l.Known())
	require.Len(t, l.Steps, 3)
	assert.Equal(t, "DEMO-4", l.Steps[0].TaskKey)
	assert.Equal(t, "Rows", l.Steps[0].Note)
	assert.Equal(t, "builder", l.Steps[1].Who)
	assert.Equal(t, "a1b2c3d4", l.Steps[2].SHA)
	assert.Contains(t, l.Steps[2].Note, "the hold was: ")
	cut := 0
	for i := range r.published {
		assert.NotContains(t, r.published[i].Payload, "hunter2")
		if r.published[i].Truncated {
			cut++
		}
	}
	assert.Equal(t, 3, cut, "only the answers were too long")
}
