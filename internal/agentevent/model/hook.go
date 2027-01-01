package model

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
)

// Hook event and tool names the service reacts to.
const (
	HookPostToolUse = "PostToolUse"
	// HookToolFailure comes in place of PostToolUse when a tool failed.
	HookToolFailure = "PostToolUseFailure"
	HookStop        = "Stop"
	// HookSessionStart comes when a session is opened, and when it goes on after
	// a resume or after its context was compacted.
	HookSessionStart = "SessionStart"
	HookSessionEnd   = "SessionEnd"
	// HookNotification is Claude Code's "needs your attention" event
	// (a permission prompt, or an idle prompt waiting for input).
	HookNotification = "Notification"
	// HookSubagentStop is the end of a sub-agent. One that ran in the
	// background may end after the turn of the session itself.
	HookSubagentStop = "SubagentStop"

	// ToolClaimTask and ToolReleaseTask are the names when the MCP server was
	// added by hand; the plugin's names differ, so match with mcptool.IsIamhero
	// and the short names below.
	ToolClaimTask   = "mcp__iamhero__claim_task"
	ToolReleaseTask = "mcp__iamhero__release_task"

	ShortClaimTask   = "claim_task"
	ShortReleaseTask = "release_task"
)

// Limits protect the indexes and the session document from oversized
// values; the payload itself is capped by the handler.
const (
	maxSessionIDLen = 128
	maxFieldLen     = 1024
	// maxMCPSessionLen is the longest X-Iamhero-Session the API accepts.
	maxMCPSessionLen   = 40
	maxDeliveryProblem = 400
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
	// AfterCompaction: a SessionStart that only tells that the context was summed up.
	AfterCompaction bool
	// ToolFailed is true when the tool response says it failed, so a
	// refused claim does not bind the session.
	ToolFailed bool
	GitRemote  string
	GitBranch  string
	StartDir   string // see Place
	RepoRoot   string
	// SessionName is the name Claude Code gave the session (it summarises
	// what the session works on, or the /rename text).
	SessionName string
	// PluginVersion is the iamhero plugin build that ran the hook ("" for
	// older hooks or a hook outside the plugin).
	PluginVersion string
	// DeliveryProblem: see Session.DeliveryProblem.
	DeliveryProblem string
	// MCPSession is the X-Iamhero-Session its MCP calls send; see MCPCaller.
	MCPSession string
	// Process is where the session runs; nil when the hook did not say.
	Process *Process
	// EndReason is why the session ended, on SessionEnd only: Claude Code's own
	// word, "" for Codex and Pi.
	EndReason string
	// ClosedAt comes with a SessionEnd of a Codex or Pi session when the runner has
	// proof that it is closed: since when it was gone, on this hub's clock. Zero: it
	// may be open and only not served any more, or the runner is too old to say.
	ClosedAt time.Time
	// CheckedAt is when the runner last saw that it is not open; with ClosedAt only.
	CheckedAt time.Time
}

// ProcessGoesOn reports whether the claude process of the ended session runs on
// with another one: after /clear and /resume.
func (h *Hook) ProcessGoesOn() bool { return h.EndReason == "clear" || h.EndReason == "resume" }

// Place is what the event says about the session's folder and repository.
func (h *Hook) Place() Place {
	return Place{Cwd: h.Cwd, StartDir: h.StartDir, RepoRoot: h.RepoRoot, GitRemote: h.GitRemote}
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
	if h.HookEvent == HookSessionEnd {
		h.EndReason = str(p["reason"], 64)
		h.ClosedAt, h.CheckedAt = moment(p["closed_at"]), moment(p["checked_at"])
		if h.CheckedAt.IsZero() {
			h.ClosedAt = time.Time{}
		}
	}
	h.AfterCompaction = h.HookEvent == HookSessionStart && str(p["source"], 64) == "compact"
	h.ToolFailed = h.HookEvent == HookToolFailure || toolFailed(p["tool_response"])
	// The hook script adds its own context under "_iamhero".
	if ctx, ok := p["_iamhero"].(map[string]any); ok {
		h.GitRemote = str(ctx["git_remote"], maxFieldLen)
		h.GitBranch = str(ctx["git_branch"], maxFieldLen)
		h.StartDir = str(ctx["start_dir"], maxFieldLen)
		h.RepoRoot = str(ctx["repo_root"], maxFieldLen)
		h.SessionName = CleanSessionName(str(ctx["session_name"], MaxSessionTitle))
		h.MCPSession = str(ctx["mcp_session"], maxMCPSessionLen)
		h.DeliveryProblem = CleanSessionName(str(ctx["delivery_problem"], maxDeliveryProblem))
		h.Process = parseProcess(ctx["process"])
		h.PluginVersion = CleanPluginVersion(str(ctx["plugin_version"], 40))
	}
	return h, nil
}

// moment reads a time, zero when it is none.
func moment(v any) time.Time {
	at, err := time.Parse(time.RFC3339, str(v, 64))
	if err != nil {
		return time.Time{}
	}
	return at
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
