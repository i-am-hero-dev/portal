package model

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
)

// Hook event and tool names the service reacts to.
const (
	HookPostToolUse = "PostToolUse"
	HookStop        = "Stop"
	HookSessionEnd  = "SessionEnd"

	ToolClaimTask   = "mcp__iamhero__claim_task"
	ToolReleaseTask = "mcp__iamhero__release_task"
)

// Limits protect the indexes and the session document from oversized
// values; the payload itself is capped by the handler.
const (
	maxSessionIDLen = 128
	maxFieldLen     = 1024
	// MaxMachineLen is the longest accepted X-Machine label.
	MaxMachineLen = 64
)

// Hook is the part of a Claude Code hook payload the service reads.
// Everything else stays in Event.Payload untouched.
type Hook struct {
	SessionID      string
	HookEvent      string
	ToolName       string
	Cwd            string
	TranscriptPath string
	// TaskKey is tool_input.task_key of claim_task / release_task.
	TaskKey string
	// ToolFailed is true when the tool response says it failed, so a
	// refused claim does not bind the session.
	ToolFailed bool
	GitRemote  string
	GitBranch  string
	// SessionName is the name Claude Code gave the session (it summarises
	// what the session works on, or the /rename text).
	SessionName string
	// PluginVersion is the iamhero plugin build that ran the hook ("" for
	// older hooks or a hook outside the plugin).
	PluginVersion string
}

// ParseHook reads the fields from a decoded hook body. Unknown fields and
// unexpected types are ignored; only a missing session_id is an error.
func ParseHook(p map[string]any) (*Hook, error) {
	h := &Hook{
		SessionID:      str(p["session_id"], maxSessionIDLen+1),
		HookEvent:      str(p["hook_event_name"], maxFieldLen),
		ToolName:       str(p["tool_name"], maxFieldLen),
		Cwd:            str(p["cwd"], maxFieldLen),
		TranscriptPath: str(p["transcript_path"], maxFieldLen),
	}
	if h.SessionID == "" {
		return nil, errx.Validation("session_id is required")
	}
	if len(h.SessionID) > maxSessionIDLen {
		return nil, errx.Validation("session_id is too long")
	}
	if in, ok := p["tool_input"].(map[string]any); ok {
		h.TaskKey = strings.TrimSpace(str(in["task_key"], 64))
	}
	h.ToolFailed = toolFailed(p["tool_response"])
	// The hook script adds its own context under "_iamhero".
	if ctx, ok := p["_iamhero"].(map[string]any); ok {
		h.GitRemote = str(ctx["git_remote"], maxFieldLen)
		h.GitBranch = str(ctx["git_branch"], maxFieldLen)
		h.SessionName = CleanSessionName(str(ctx["session_name"], MaxSessionTitle))
		h.PluginVersion = CleanPluginVersion(str(ctx["plugin_version"], 40))
	}
	return h, nil
}

// toolFailed reports an MCP error result. The response is either an object
// with isError or a JSON string holding one; anything else counts as success.
func toolFailed(resp any) bool {
	switch r := resp.(type) {
	case map[string]any:
		failed, _ := r["isError"].(bool)
		return failed
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(r), &m) == nil {
			failed, _ := m["isError"].(bool)
			return failed
		}
	}
	return false
}

// str returns v as a string cut to max bytes on a rune boundary.
func str(v any, max int) string {
	s, _ := v.(string)
	return Truncate(s, max)
}

// Truncate cuts s to at most max bytes without splitting a rune.
func Truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// CleanPluginVersion keeps a plugin version only when it is made of version
// characters; the value comes from the machine and is shown and logged.
func CleanPluginVersion(v string) string {
	for _, r := range v {
		ok := r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '-' || r == '+'
		if !ok {
			return ""
		}
	}
	return v
}
