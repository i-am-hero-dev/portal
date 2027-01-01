package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

const firstAsked, secondAsked = "0000000000000000000000a1", "0000000000000000000000a2"

var unansweredTwice = []model.Reason{
	{Kind: model.EventUnanswered, TaskKey: "DEMO-1", Who: firstAsked},
	{Kind: model.EventUnanswered, TaskKey: "DEMO-1", Who: secondAsked},
}

func oneCall(t *testing.T, tool, input string, refused bool) []runnermodel.SessionEvent {
	t.Helper()
	return []runnermodel.SessionEvent{
		stored(t, agent.EventToolUse, &agent.ToolCall{ID: "1", Name: ownTools + tool, Input: json.RawMessage(input)}),
		stored(t, agent.EventToolResult, &agent.ToolCall{ID: "1", Output: `{}`, IsError: refused}),
	}
}

func TestMissedComments(t *testing.T) {
	both := []string{firstAsked, secondAsked}
	onTask := func(field, value string) string { return `{"task_key":"DEMO-1","` + field + `":"` + value + `"}` }
	for name, c := range map[string]struct {
		tool, input string
		refused     bool
		want        []string
	}{
		"a restart for one":            {"start_review", onTask("comment_id", firstAsked), false, []string{secondAsked}},
		"a restart that notes another": {"start_review", `{"task_key":"DEMO-1","comment_id":"` + firstAsked + `","note":"` + secondAsked + ` is next"}`, false, []string{secondAsked}},
		"a refused restart":            {"start_review", onTask("comment_id", firstAsked), true, both},
		"a message that names":         {"send_session_message", onTask("text", "answer "+secondAsked), false, []string{firstAsked}},
		"a message of another task":    {"send_session_message", `{"task_key":"DEMO-2","text":"like ` + secondAsked + `"}`, false, both},
		"an unrelated write":           {"update_task", onTask("description", firstAsked), false, both},
		"another review":               {"start_review", onTask("sha", "abc"), false, both},
		"only read":                    {"get_task", onTask("comment_id", firstAsked), false, both},
		"a reason for the task alone":  {"wal_append", `{"body":"DEMO-1: restarted the round"}`, false, both},
		"a reason for one comment":     {"wal_append", `{"body":"DEMO-1: started the round for ` + firstAsked + ` again"}`, false, []string{secondAsked}},
		"an id on another line":        {"wal_append", `{"body":"DEMO-1: waits\nsee ` + firstAsked + `"}`, false, both},
		"an id on another task's line": {"wal_append", `{"body":"DEMO-12: waits like ` + firstAsked + `"}`, false, both},
		"a refused entry":              {"wal_append", `{"body":"DEMO-1: waits on ` + firstAsked + `"}`, true, both},
		"an id cut one too short":      {"send_session_message", onTask("text", firstAsked[:23]), false, both},
	} {
		assert.Equal(t, c.want, missedComments(unansweredTwice, oneCall(t, c.tool, c.input, c.refused)), name)
	}
}

// The heartbeat repeats the comment that a run passed over, not the one it handled.
func TestKnows_EachUnansweredComment(t *testing.T) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	told := []model.Run{{Through: at.Add(time.Minute), Log: &model.Log{Woke: unansweredTwice, MissedComments: []string{secondAsked}}}}
	of := func(comment string) *model.Event {
		return &model.Event{Kind: model.EventUnanswered, TaskKey: "DEMO-1", Detail: comment, At: at}
	}
	assert.True(t, knows(told, of(firstAsked)))
	assert.False(t, knows(told, of(secondAsked)))
	assert.True(t, knows(append(told, told[0]), of(secondAsked)), "a second run that passes it over counts")
}
