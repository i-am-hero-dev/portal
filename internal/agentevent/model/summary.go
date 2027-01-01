package model

import (
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SummaryMax is the longest summary shown for one event (runes).
const SummaryMax = 120

// HookUserPrompt is the hook event that carries the person's prompt.
const HookUserPrompt = "UserPromptSubmit"

// Activity is one hook event reduced to what the task page shows: when, what
// kind of event, which tool and a one-line summary of its input. It never
// carries tool output (tool_response is not even loaded from the database).
// Summary and Tool are agent-written text: escape them on output.
type Activity struct {
	At time.Time
	// Hook is hook_event_name: PostToolUse, UserPromptSubmit, Stop...
	Hook string
	// Tool is the short tool name ("Bash", "claim_task"); for events that
	// are not tool calls it is a label such as "prompt" or "stop".
	Tool    string
	Summary string
	// Session is the session that sent the event.
	Session string
	// Failed: the tool said that the call failed.
	Failed bool
}

// Summarize reduces a stored event to an Activity. e only needs the fields
// the storage projection loads: ReceivedAt, HookEvent, ToolName, Cwd,
// SessionID and payload.tool_input.{command,file_path,path,notebook_path,
// pattern,task_key,status} / payload.prompt.
func Summarize(e *Event) Activity {
	a := Activity{At: e.ReceivedAt, Hook: e.HookEvent, Session: e.SessionID, Failed: e.Failed}
	in := asMap(e.Payload["tool_input"])
	switch {
	case e.HookEvent == HookUserPrompt:
		a.Tool = "prompt"
		a.Summary = clip(firstLine(text(e.Payload["prompt"])))
	case e.ToolName != "":
		a.Tool = ShortTool(e.ToolName)
		a.Summary = toolSummary(e, a.Tool, in)
	default:
		a.Tool, a.Summary = hookLabel(e.HookEvent), ""
	}
	return a
}

// toolSummary picks the one input field that says what the tool did.
func toolSummary(e *Event, tool string, in map[string]any) string {
	switch {
	case strings.HasPrefix(e.ToolName, "mcp__iamhero__"), strings.HasPrefix(e.ToolName, "mcp__plugin_iamhero_iamhero__"):
		// iamhero calls: the task and the status it was moved to.
		return clip(strings.TrimSpace(text(in["task_key"]) + " " + text(in["status"])))
	case tool == "Bash":
		return clip(firstLine(text(in["command"])))
	case tool == "Edit" || tool == "Write" || tool == "MultiEdit" || tool == "Read":
		return clip(relPath(text(in["file_path"]), e.Cwd))
	case tool == "NotebookEdit":
		return clip(relPath(text(in["notebook_path"]), e.Cwd))
	case tool == "Grep" || tool == "Glob":
		return clip(text(in["pattern"]))
	}
	return ""
}

// hookLabel names events that are not tool calls.
func hookLabel(hook string) string {
	switch hook {
	case HookStop:
		return "stop"
	case HookSessionEnd:
		return "session end"
	case "SessionStart":
		return "session start"
	case "":
		return "event"
	}
	return hook
}

// relPath shows p relative to cwd when it lies below it; long absolute
// paths otherwise crowd out the part that matters.
func relPath(p, cwd string) string {
	if cwd != "" && strings.HasPrefix(p, strings.TrimSuffix(cwd, "/")+"/") {
		return p[len(strings.TrimSuffix(cwd, "/"))+1:]
	}
	return p
}

// firstLine returns the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

// clip cuts s to SummaryMax runes.
func clip(s string) string {
	if r := []rune(s); len(r) > SummaryMax {
		return string(r[:SummaryMax-1]) + "…"
	}
	return s
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// asMap reads a nested document whichever type the driver decoded it to.
func asMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case bson.M:
		return m
	case bson.D:
		out := make(map[string]any, len(m))
		for _, e := range m {
			out[e.Key] = e.Value
		}
		return out
	}
	return nil
}

// Feed is what the Agent tab shows about a task's hook events.
type Feed struct {
	// Recent: the latest events, newest first.
	Recent []Activity
	// Prompt is the latest UserPromptSubmit, nil when none was recorded.
	Prompt *Activity
	// Beats are the times of events in the heartbeat window, so the
	// heartbeat strip can show real activity beside claim renewals.
	Beats []time.Time
}
