package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func writes(t *testing.T, path string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"file_path": path})
	require.NoError(t, err)
	return raw
}

func TestJudge_Decide(t *testing.T) {
	work, away := t.TempDir(), t.TempDir()
	require.NoError(t, os.Symlink(away, filepath.Join(work, "link")))
	require.NoError(t, os.Symlink(filepath.Join(away, "gone"), filepath.Join(work, "broken")))
	const yes = `{"decision":"allow","reason":"fine"}`
	bash := json.RawMessage(`{"command":"git commit -m x"}`)
	tests := []struct {
		name, tool, answer, agent string
		input                     json.RawMessage
		err                       error
		want, reason              string
		notAsked                  bool
	}{
		{name: "an edit in the working folder needs no model", tool: "Edit", input: writes(t, filepath.Join(work, "docs", "new.md")), want: model.Allow, notAsked: true},
		{name: "outside, the judge cannot allow it", tool: "Write", input: writes(t, filepath.Join(away, "x")), answer: yes, want: judgeAsk, reason: "outside"},
		{name: "outside, it can refuse", tool: "Write", input: writes(t, filepath.Join(away, "x")), answer: `{"decision":"deny","reason":"home"}`, want: model.Deny},
		{name: "up and out", tool: "Write", input: writes(t, work+"/../x"), answer: yes, want: judgeAsk},
		{name: "through a link", tool: "Write", input: writes(t, filepath.Join(work, "link", "x")), answer: yes, want: judgeAsk},
		{name: "a broken link", tool: "Write", input: writes(t, filepath.Join(work, "broken")), answer: yes, want: judgeAsk},
		{name: "a relative path", tool: "Write", input: writes(t, "x"), answer: yes, want: judgeAsk},
		{name: "a git hook is not a plain file", tool: "Write", input: writes(t, filepath.Join(work, ".git", "hooks", "pre-commit")), answer: `{"decision":"ask","reason":"hook"}`, want: judgeAsk, reason: "hook"},
		{name: "allowed by the judge", tool: "Bash", input: bash, answer: yes, want: model.Allow, reason: "fine"},
		{name: "refused by the judge", tool: "Bash", input: bash, answer: `{"decision":"deny","reason":"pushes to main"}`, want: model.Deny, reason: "pushes to main"},
		{name: "a question is the owner's", tool: model.QuestionTool, input: json.RawMessage(`{}`), answer: yes, want: judgeAsk, notAsked: true},
		{name: "unknown agent", tool: "Bash", agent: "-", input: bash, answer: yes, want: judgeAsk, notAsked: true},
		{name: "too long", tool: "Bash", input: json.RawMessage(`"` + strings.Repeat("x", maxJudgeInput) + `"`), answer: yes, want: judgeAsk, notAsked: true},
		{name: "input that is no JSON", tool: "Bash", input: json.RawMessage(`{`), answer: yes, want: judgeAsk, notAsked: true},
		{name: "the judge fails", tool: "Bash", input: bash, answer: yes, err: errors.New("no network"), want: judgeAsk},
		{name: "the judge says nothing", tool: "Bash", input: bash, want: judgeAsk},
		{name: "an unknown word", tool: "Bash", input: bash, answer: `{"decision":"yes","reason":"x"}`, want: judgeAsk},
		{name: "no reason", tool: "Bash", input: bash, answer: `{"decision":"allow","reason":" "}`, want: judgeAsk},
		{name: "two answers", tool: "Bash", input: bash, answer: yes + yes, want: judgeAsk},
		{name: "text around it", tool: "Bash", input: bash, answer: "Sure: " + yes, want: judgeAsk},
	}
	for i := range tests {
		tt := &tests[i]
		t.Run(tt.name, func(t *testing.T) {
			asked := ""
			j := judge{Ask: func(_ context.Context, name, _, _ string) (string, error) { asked = name; return tt.answer, tt.err }}
			agent := "claude-opus-5-6"
			if tt.agent != "" {
				agent = ""
			}
			v := j.decide(t.Context(), &judgeCase{Tool: tt.tool, Input: tt.input, Folder: work, AgentModel: agent})
			require.Equal(t, tt.want, v.Decision, v.Reason)
			require.Contains(t, v.Reason, tt.reason)
			require.NotEmpty(t, v.Reason)
			require.Equal(t, tt.notAsked, asked == "")
			if !tt.notAsked {
				require.NotEqual(t, agent, asked, "never the model that asks")
			}
		})
	}
}

func TestJudge_StopsWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	j := judge{Ask: func(ctx context.Context, _, _, _ string) (string, error) { <-ctx.Done(); return "", ctx.Err() }}
	v := j.decide(ctx, &judgeCase{Tool: "Bash", Input: json.RawMessage(`{}`), Folder: t.TempDir(), AgentModel: "claude-opus-5-6"})
	require.Equal(t, judgeAsk, v.Decision)
}

// An allow that comes after the time is up is no allow, whether the model was
// slow or did not notice that it had been stopped.
func TestJudge_LateAllow(t *testing.T) {
	for _, after := range []time.Duration{judgeTime + time.Millisecond, judgeTime + time.Second, time.Hour} {
		synctest.Test(t, func(t *testing.T) {
			j := judge{Ask: func(context.Context, string, string, string) (string, error) {
				time.Sleep(after)
				return `{"decision":"allow","reason":"late"}`, nil
			}}
			start := time.Now()
			v := j.decide(t.Context(), &judgeCase{Tool: "Bash", Input: json.RawMessage(`{"command":"git status"}`), Folder: "/work", AgentModel: "claude-opus-5-6"})
			require.Equal(t, judgeAsk, v.Decision, after)
			require.Equal(t, judgeTime, time.Since(start), "it does not wait for the late answer")
			time.Sleep(after) // the late answer comes and goes nowhere
			synctest.Wait()
		})
	}
}

func TestJudgeModel(t *testing.T) {
	for agent, want := range map[string]string{"": "", "claude-sonnet-5-6": "claude-opus-5-6", "claude-opus-5-6": "claude-sonnet-5-6", "claude-fable-5-2": "claude-sonnet-5-6", "gpt-5": "claude-sonnet-5-6"} {
		require.Equal(t, want, judgeModel(agent), agent)
	}
}
