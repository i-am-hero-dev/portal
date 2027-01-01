package service

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// maxUseText is how much of the input and of the error of a call is shown, in
// characters.
//
// The events are stored without credentials. They are masked once more, and only
// the beginning maxUseBytes: that takes long, and a call can write a whole page.
const (
	maxUseText  = 160
	maxUseBytes = 2 * maxUseText
)

func useText(s string) string { return oneLine(s[:min(len(s), maxUseBytes)], maxUseText) }

// callsOf reads the calls of a session, the oldest first, and their answers by
// the id of the call. lost: an event cannot be read, or a call of any tool has no
// answer.
func callsOf(events []runnermodel.SessionEvent) (calls []agent.Event, answers map[string]*agent.ToolCall, lost bool) {
	answers = map[string]*agent.ToolCall{}
	for i := range events {
		var e agent.Event
		switch {
		case json.Unmarshal([]byte(events[i].Payload), &e) != nil || e.Tool == nil:
			lost = true
		case events[i].Kind == string(agent.EventToolResult):
			answers[e.Tool.ID] = e.Tool
		default:
			calls = append(calls, e)
		}
	}
	for i := range calls {
		lost = lost || answers[calls[i].Tool.ID] == nil
	}
	return calls, answers, lost
}

// usesOf are all calls of a session, of iamhero's tools and of others, the
// oldest first, without credentials: those after the first skip ones, up to
// limit. all is how many there are. lost: a call or its answer is not there.
func usesOf(events []runnermodel.SessionEvent, skip, limit int) (uses []model.ToolUse, all int, lost bool) {
	calls, answers, lost := callsOf(events)
	all = len(calls)
	calls = calls[min(skip, all):]
	calls = calls[:min(limit, len(calls))]
	uses = make([]model.ToolUse, 0, len(calls))
	for i := range calls {
		call := calls[i].Tool
		u := model.ToolUse{At: calls[i].Time.UTC(), Tool: toolName(call), Input: useText(string(call.Input))}
		answer := answers[call.ID]
		if u.NoAnswer = answer == nil; !u.NoAnswer && answer.IsError {
			u.Error = cmp.Or(useText(answer.Output), "no reason was given")
		}
		uses = append(uses, u)
	}
	return uses, all, lost
}

func toolName(call *agent.ToolCall) string { return useText(strings.TrimPrefix(call.Name, ownTools)) }

// countTools counts the calls of a session by tool, the most used first.
func countTools(events []runnermodel.SessionEvent) []model.ToolCount {
	calls, answers, _ := callsOf(events)
	var out []model.ToolCount
	for i := range calls {
		name, answer := toolName(calls[i].Tool), answers[calls[i].Tool.ID]
		at := slices.IndexFunc(out, func(c model.ToolCount) bool { return c.Tool == name })
		if at < 0 {
			at, out = len(out), append(out, model.ToolCount{Tool: name})
		}
		out[at].Count++
		if answer != nil && answer.IsError {
			out[at].Errors++
		}
	}
	slices.SortStableFunc(out, func(a, b model.ToolCount) int { return cmp.Or(b.Count-a.Count, cmp.Compare(a.Tool, b.Tool)) })
	return out
}
