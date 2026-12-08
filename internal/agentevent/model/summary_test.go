package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

const toolInput = "tool_input"

func ev(hook, tool, cwd string, payload bson.M) *model.Event {
	return &model.Event{HookEvent: hook, ToolName: tool, Cwd: cwd, Payload: payload, SessionID: "s1"}
}

func TestSummarize(t *testing.T) {
	long := strings.Repeat("ж", 300)
	tests := []struct {
		name         string
		e            *model.Event
		tool, expect string
	}{
		{"bash first line", ev("PostToolUse", "Bash", "/r", bson.M{toolInput: bson.M{"command": "go test ./...\nsecond"}}), "Bash", "go test ./..."},
		{"bash skips leading blank lines", ev("PostToolUse", "Bash", "/r", bson.M{toolInput: bson.M{"command": "\n\n  make lint"}}), "Bash", "make lint"},
		{"edit relative to cwd", ev("PostToolUse", "Edit", "/r/app", bson.M{toolInput: bson.M{"file_path": "/r/app/internal/x.go"}}), "Edit", "internal/x.go"},
		{"read outside cwd stays absolute", ev("PostToolUse", "Read", "/r/app", bson.M{toolInput: bson.M{"file_path": "/etc/hosts"}}), "Read", "/etc/hosts"},
		{"sibling dir with common prefix is not relative", ev("PostToolUse", "Write", "/r/app", bson.M{toolInput: bson.M{"file_path": "/r/app2/y.go"}}), "Write", "/r/app2/y.go"},
		{"grep pattern", ev("PostToolUse", "Grep", "/r", bson.M{toolInput: bson.M{"pattern": "func Foo"}}), "Grep", "func Foo"},
		{"glob pattern", ev("PostToolUse", "Glob", "/r", bson.M{toolInput: bson.M{"pattern": "**/*.go"}}), "Glob", "**/*.go"},
		{"iamhero tool with key and status", ev("PostToolUse", "mcp__iamhero__update_task", "/r", bson.M{toolInput: bson.M{"task_key": "HERO-32", "status": "in_progress"}}), "update_task", "HERO-32 in_progress"},
		{"iamhero claim", ev("PostToolUse", "mcp__iamhero__claim_task", "/r", bson.M{toolInput: bson.M{"task_key": "HERO-32"}}), "claim_task", "HERO-32"},
		{"other mcp tool: name only", ev("PostToolUse", "mcp__other__thing", "/r", bson.M{toolInput: bson.M{"x": "y"}}), "thing", ""},
		{"unknown tool: name only", ev("PostToolUse", "WebFetch", "/r", bson.M{toolInput: bson.M{"url": "https://x"}}), "WebFetch", ""},
		{"prompt first line", ev("UserPromptSubmit", "", "/r", bson.M{"prompt": "fix the bug\nmore detail"}), "prompt", "fix the bug"},
		{"stop", ev("Stop", "", "/r", bson.M{}), "stop", ""},
		{"nested document as bson.D", ev("PostToolUse", "Bash", "/r", bson.M{toolInput: bson.D{{Key: "command", Value: "ls"}}}), "Bash", "ls"},
		{"missing tool_input", ev("PostToolUse", "Bash", "/r", bson.M{}), "Bash", ""},
		{"capped at 120 runes", ev("PostToolUse", "Bash", "/r", bson.M{toolInput: bson.M{"command": long}}), "Bash", strings.Repeat("ж", 119) + "…"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := model.Summarize(tc.e)
			assert.Equal(t, tc.tool, a.Tool)
			assert.Equal(t, tc.expect, a.Summary)
		})
	}
}

// Output of a tool is never read, whatever the payload holds.
func TestSummarize_IgnoresToolResponse(t *testing.T) {
	a := model.Summarize(ev("PostToolUse", "Bash", "/r", bson.M{
		toolInput:       bson.M{"command": "ls"},
		"tool_response": bson.M{"stdout": "SECRET-OUTPUT"},
	}))
	assert.NotContains(t, a.Summary+a.Tool, "SECRET")
}
