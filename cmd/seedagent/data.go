package main

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

const seedCwd = "/Users/dev/code/some/very/long/project/path"

// longPrompt is Ukrainian on purpose: wide glyphs and long words are what
// break narrow layouts.
const longPrompt = "Будь ласка, перевір, чому картка активності не оновлюється після того, як агент завершив роботу над завданням, і виправ це так, щоб крапка свіжості показувала правильний стан навіть коли потік подій тимчасово недоступний."

// seedEvents makes 10 hook events over the last ~10 minutes, oldest first;
// the shapes are the ones Summarize reads (tool_input.command, file_path,
// task_key, prompt). None has expireAt, like events of a bound session.
func seedEvents(t *seedTarget) []any {
	type ev struct {
		hook, tool string
		payload    bson.M
	}
	longCmd := "cd /Users/dev/code/some/very/long/project/path && go test ./internal/... -run 'TestSomethingWithAVeryLongName' -count=1 -v -race -timeout 120s 2>&1 | tail -n 200"
	longFile := seedCwd + "/internal/some/deeply/nested/package/with/a/long/name/handlers/some_handler_with_long_name.go"
	evs := []ev{
		{"UserPromptSubmit", "", bson.M{"prompt": longPrompt}},
		{model.HookPostToolUse, "mcp__iamhero__claim_task", toolIn(bson.M{"task_key": t.TaskKey})},
		{model.HookPostToolUse, "Bash", toolIn(bson.M{"command": longCmd})},
		{model.HookPostToolUse, "Edit", toolIn(bson.M{"file_path": longFile})},
		{model.HookPostToolUse, "Bash", toolIn(bson.M{"command": "make lint"})},
		{model.HookPostToolUse, "Edit", toolIn(bson.M{"file_path": longFile})},
		{model.HookPostToolUse, "mcp__iamhero__update_task", toolIn(bson.M{"task_key": t.TaskKey, "status": "in_progress"})},
		{model.HookPostToolUse, "Bash", toolIn(bson.M{"command": longCmd})},
		{model.HookPostToolUse, "mcp__iamhero__update_task", toolIn(bson.M{"task_key": t.TaskKey, "status": "review"})},
		{model.HookStop, "", bson.M{}},
	}
	out := make([]any, 0, len(evs))
	for i, e := range evs {
		// The last event is "now"; the others are a minute apart before it.
		at := t.Now.Add(-time.Duration(len(evs)-1-i) * time.Minute)
		p := e.payload
		p["session_id"], p["hook_event_name"], p["cwd"] = t.SessionID, e.hook, seedCwd
		if e.tool != "" {
			p["tool_name"] = e.tool
		}
		out = append(out, model.Event{
			TenantID: t.TenantID, SessionID: t.SessionID, HookEvent: e.hook, ToolName: e.tool, Cwd: seedCwd,
			Machine: "seed-mac", TaskID: &t.TaskID, TaskKey: t.TaskKey, ReceivedAt: at, Payload: p,
		})
	}
	return out
}

// seedTranscript makes 60 turns: 15 rounds of prompt, answer (one with a
// fenced code block), tool call and a second tool call. Turns are spread
// across the interval so the task's share is all of them.
func seedTranscript(t *seedTarget, started time.Time) model.Transcript {
	var turns []model.Turn
	step := t.Now.Sub(started) / 61
	at := func(n int) time.Time { return started.Add(step * time.Duration(n+1)) }
	for i := 1; i <= 15; i++ {
		answer := fmt.Sprintf("Round %d: looking at the handler first.", i)
		if i == 3 {
			answer = "Here is the fix:\n\n```go\nfunc refresh(ctx context.Context) error {\n\treturn fmt.Errorf(\"refresh: %w\", ctx.Err())\n}\n```\n\nThen run the tests."
		}
		n := len(turns)
		turns = append(turns,
			model.Turn{At: at(n), Role: model.RoleUser, Text: fmt.Sprintf("Крок %d. %s", i, longPrompt)},
			model.Turn{At: at(n + 1), Role: model.RoleAssistant, Text: answer},
			model.Turn{At: at(n + 2), Role: model.RoleTool, Tool: "Bash", Input: `{"command":"go test ./internal/... -run 'TestSomethingWithAVeryLongName' -count=1 -v -race"}`},
			model.Turn{At: at(n + 3), Role: model.RoleTool, Tool: "Edit", Input: `{"file_path":"` + seedCwd + `/internal/some/deeply/nested/package/handler.go"}`},
		)
	}
	times := make([]time.Time, len(turns))
	for i := range turns {
		times[i] = turns[i].At
	}
	return model.Transcript{
		TenantID: t.TenantID, SessionID: t.SessionID, Machine: "seed-mac", Cwd: seedCwd, GitBranch: "main",
		StartedAt: started, LastAt: times[len(times)-1], Turns: turns, TurnTimes: times, UpdatedAt: t.Now,
	}
}

// toolIn wraps tool parameters the way a PostToolUse payload carries them.
func toolIn(in bson.M) bson.M { return bson.M{"tool_input": in} }
