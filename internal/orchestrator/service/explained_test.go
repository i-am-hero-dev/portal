package service

import (
	"encoding/json"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	runnermodel "iamhero.dev/internal/runner/model"
)

func TestExplained(t *testing.T) {
	var events []runnermodel.SessionEvent
	add := func(id, tool string, in map[string]any, refused bool) {
		body, err := json.Marshal(in)
		require.NoError(t, err)
		for _, e := range []agent.Event{
			{Kind: agent.EventToolUse, Tool: &agent.ToolCall{ID: id, Name: tool, Input: body}},
			{Kind: agent.EventToolResult, Tool: &agent.ToolCall{ID: id, Output: "{}", IsError: refused}},
		} {
			payload, perr := json.Marshal(e)
			require.NoError(t, perr)
			events = append(events, runnermodel.SessionEvent{Kind: string(e.Kind), Payload: string(payload)})
		}
	}
	add("1", "mcp__iamhero__get_task", map[string]any{"task_key": "DEMO-1"}, false)
	add("2", "mcp__iamhero__assign_task", map[string]any{"task_key": "DEMO-2", "text": "DEMO-9 is another one"}, false)
	add("3", "mcp__iamhero__update_task", map[string]any{"task_key": "DEMO-3", "status": "done"}, true)
	add("4", "mcp__iamhero__wal_append", map[string]any{"title": "DEMO-4: waits", "body": "DEMO-51: waits for the deploy\nDEMO-6 is like DEMO-51: it waits\n- [DEMO-16](https://example.org/DEMO-17), DEMO-18, [DEMO-19](https://example.org/a,DEMO-20?of=[DEMO-21]): wait", "task_keys": []string{"DEMO-7"}}, false)
	add("5", "mcp__iamhero__wal_append", map[string]any{"title": "tick", "body": "DEMO-8: waits"}, true)
	add("6", "Bash", map[string]any{"body": "DEMO-10: waits"}, false)
	add("7", "mcp__iamhero__comment_task", map[string]any{"task_key": "DEMO-11", "body": "DEMO-12: is another one"}, false)
	add("8", "mcp__iamhero__ask_owner", map[string]any{"task_key": "DEMO-13", "questions": []map[string]any{{"text": "Before DEMO-14 or after it?"}}}, false)
	add("9", "mcp__iamhero__get_task", map[string]any{"task_key": "DEMO-15"}, true)
	steps, _ := stepsOf(events)
	got := explained(events, steps)
	for key, want := range map[string]bool{
		"DEMO-1": false, "DEMO-2": true, "DEMO-3": true, "DEMO-4": false, "DEMO-5": false, "DEMO-51": true, "DEMO-6": false, "DEMO-7": false, "DEMO-8": false,
		"DEMO-9": false, "DEMO-10": false, "DEMO-11": true, "DEMO-12": false, "DEMO-13": true, "DEMO-14": false, "DEMO-15": false, "": false,
		"DEMO-16": true, "DEMO-17": false, "DEMO-18": true, "DEMO-19": true, "DEMO-20": false, "DEMO-21": false,
	} {
		assert.Equal(t, want, got[key], key)
	}
}

func TestReasonLine(t *testing.T) {
	for line, want := range map[string]string{
		"DEMO-4: waits": "DEMO-4", "- DEMO-4: waits": "DEMO-4", "* **DEMO-4:** waits": "DEMO-4", "**DEMO-4**: waits": "DEMO-4", "  `DEMO-4`: waits": "DEMO-4",
		"done\nDEMO-4, DEMO-12: both wait": "DEMO-4, DEMO-12", "DEMO-4:waits": "DEMO-4",
		"1. DEMO-4: waits": "DEMO-4", "### DEMO-4: waits": "DEMO-4", "[DEMO-4](https://example.com/t/DEMO-4): waits": "[DEMO-4](https://example.com/t/DEMO-4)", "[DEMO-4](https://example.com/t/DEMO-4) waits": "", "1 DEMO-4: waits": "",
		"": "", "DEMO-4": "", "DEMO-4:": "", "DEMO-4: ": "", "**DEMO-4:**": "", "DEMO-4:\nwaits": "", "DEMO-4 waits": "", "DEMO-4 waits: a deploy": "", "demo-4: waits": "", "DEMO-: waits": "",
		"xDEMO-4: waits": "", "DEMO-4x: waits": "", "see DEMO-4: waits": "", "DEMO-4 and more: waits": "",
	} {
		got := ""
		if m := reasonLine.FindStringSubmatch(line); m != nil {
			got = m[1]
		}
		assert.Equal(t, want, got, "%q", line)
	}
}
