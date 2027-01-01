package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

func TestStepOf(t *testing.T) {
	type in = map[string]any
	for _, c := range []struct {
		name, tool string
		in         in
		answer     string
		refused    bool
		want       *model.Step
	}{
		{"an assignment", "assign_task", in{"task_key": "DEMO-1", "session_id": "s1", "note": "rule 4: free\nsession", "text": "yours"}, `{"task_key":"DEMO-1","assignment":{"session_name":"builder"}}`, false,
			&model.Step{Tool: "assign_task", TaskKey: "DEMO-1", Who: "builder", SessionID: "s1", Note: "rule 4: free session"}},
		{"a review", "start_review", in{"task_key": "DEMO-1", "sha": "a1b2c3d4", "reviewer": "Codex", "session_id": "s2"}, `{}`, false,
			&model.Step{Tool: "start_review", TaskKey: "DEMO-1", Who: "Codex", SessionID: "s2", SHA: "a1b2c3d4"}},
		{"a new task", "create_task", in{"project_key": "DEMO", "title": "Fix it"}, `{"task":{"key":"DEMO-9"}}`, false,
			&model.Step{Tool: "create_task", TaskKey: "DEMO-9", Note: "Fix it"}},
		{"a question", "ask_owner", in{"task_key": "DEMO-1", "questions": []in{{"text": "Which one?"}}}, `{"ids":["Q1"]}`, false,
			&model.Step{Tool: "ask_owner", TaskKey: "DEMO-1", Note: "Which one?"}},
		{"a cleared mark", "clear_mark", in{"project_key": "DEMO", "mark_id": "m1"}, `{"mark":{"id":"m1","kind":"hold","sha":"a1b2c3d4","reason":"count the rows"}}`, false,
			&model.Step{Tool: "clear_mark", SHA: "a1b2c3d4", Note: "the hold was: count the rows"}},
		{"a refusal", "assign_task", in{"task_key": "DEMO-1", "session_id": "s1"}, "session not found", true,
			&model.Step{Tool: "assign_task", TaskKey: "DEMO-1", Who: "s1", SessionID: "s1", Error: "session not found"}},
		{"a failed read", "get_task", in{"task_key": "DEMO-1"}, "", true, &model.Step{Tool: "get_task", TaskKey: "DEMO-1", Error: "no reason was given"}},
		{"an unknown tool", "rm", in{"task_key": "x\ny"}, "unknown tool", true, &model.Step{Tool: "rm", Error: "unknown tool"}},
		{"an input of another shape", "assign_task", in{"task_key": 1}, "invalid input", true, &model.Step{Tool: "assign_task", Error: "invalid input"}},
		{"a read", "get_task", in{"task_key": "DEMO-1"}, `{}`, false, nil},
	} {
		args, err := json.Marshal(c.in)
		require.NoError(t, err)
		assert.Equal(t, c.want, stepOf(c.tool, args, &agent.ToolCall{Output: c.answer, IsError: c.refused}), c.name)
	}
}

func TestStepText_ShortAndWithoutCredentials(t *testing.T) {
	assert.NotContains(t, stepText("password=hunter2hunter2"), "hunter2")
	long := stepText(strings.Repeat("ї", 1000))
	assert.Equal(t, maxStepText, utf8.RuneCountInString(long))
	assert.True(t, strings.HasSuffix(long, "…"))
}

func called(t *testing.T, id, tool string) runnermodel.SessionEvent {
	t.Helper()
	return stored(t, agent.EventToolUse, &agent.ToolCall{ID: id, Name: tool, Input: json.RawMessage(`{"task_key":"DEMO-1"}`)})
}

func answered(t *testing.T, id string) runnermodel.SessionEvent {
	t.Helper()
	return stored(t, agent.EventToolResult, &agent.ToolCall{ID: id, Output: `{}`})
}

func stored(t *testing.T, kind agent.EventKind, call *agent.ToolCall) runnermodel.SessionEvent {
	t.Helper()
	body, err := json.Marshal(agent.Event{Kind: kind, Tool: call, Time: time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC)})
	require.NoError(t, err)
	return runnermodel.SessionEvent{Kind: string(kind), Payload: string(body)}
}

func TestStepsOf_KnowsWhatItCannotRead(t *testing.T) {
	const comment, read = ownTools + "comment_task", ownTools + "get_task"
	cut := func(kind agent.EventKind) runnermodel.SessionEvent {
		return runnermodel.SessionEvent{Kind: string(kind), Payload: `{"kind":"tool…[truncated]`, Truncated: true}
	}
	long := func(id string, refused bool) runnermodel.SessionEvent {
		e := stored(t, agent.EventToolResult, &agent.ToolCall{ID: id, Output: `{"task":…[truncated]`, IsError: refused})
		e.Truncated = true
		return e
	}
	for name, c := range map[string]struct {
		events  []runnermodel.SessionEvent
		steps   int
		refused int
		lost    bool
	}{
		"nothing":                       {},
		"answers in another order":      {events: []runnermodel.SessionEvent{called(t, "a", comment), called(t, "b", comment), answered(t, "b"), answered(t, "a")}, steps: 2},
		"tools of the agent itself":     {events: []runnermodel.SessionEvent{called(t, "a", "ToolSearch"), answered(t, "a")}},
		"a name without its prefix":     {events: []runnermodel.SessionEvent{called(t, "a", "update_task"), long("a", true)}}, // no such tool: nothing was done
		"one of them without an answer": {events: []runnermodel.SessionEvent{called(t, "a", comment), answered(t, "a"), called(t, "b", "Bash")}, steps: 1, lost: true},
		"a change without its answer":   {events: []runnermodel.SessionEvent{called(t, "a", comment), called(t, "b", comment), answered(t, "a")}, steps: 1, lost: true},
		"a read without its answer":     {events: []runnermodel.SessionEvent{called(t, "a", read)}, lost: true},
		"long answers":                  {events: []runnermodel.SessionEvent{called(t, "a", comment), called(t, "b", read), long("b", false), long("a", false)}, steps: 1},
		"long refusals":                 {events: []runnermodel.SessionEvent{called(t, "a", comment), called(t, "b", read), long("a", true), long("b", true)}, steps: 2, refused: 2},
		"a long answer and a lost one":  {events: []runnermodel.SessionEvent{called(t, "a", comment), called(t, "b", read), long("b", false)}, lost: true},
		"a cut answer of nobody":        {events: []runnermodel.SessionEvent{called(t, "a", comment), cut(agent.EventToolResult)}, lost: true},
		"a new task without its key":    {events: []runnermodel.SessionEvent{called(t, "a", ownTools+"create_task"), answered(t, "a")}, steps: 1, lost: true},
		"a cleared mark without it":     {events: []runnermodel.SessionEvent{called(t, "a", ownTools+"clear_mark"), answered(t, "a")}, steps: 1, lost: true},
		"a new task that was refused":   {events: []runnermodel.SessionEvent{called(t, "a", ownTools+"create_task"), long("a", true)}, steps: 1, refused: 1},
		"a call too long to be read":    {events: []runnermodel.SessionEvent{cut(agent.EventToolUse), answered(t, "a")}, lost: true},
		"an event that is no tool call": {events: []runnermodel.SessionEvent{stored(t, agent.EventToolUse, nil)}, lost: true},
	} {
		steps, lost := stepsOf(c.events)
		assert.Len(t, steps, c.steps, name)
		assert.Equal(t, c.lost, lost, name)
		refused := 0
		for i := range steps {
			assert.False(t, steps[i].At.IsZero(), name)
			if steps[i].Error != "" {
				refused++
			}
		}
		assert.Equal(t, c.refused, refused, name)
	}
}
