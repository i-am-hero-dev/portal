package hookcli

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rec(kind, ts string, content any, extra map[string]any) map[string]any {
	r := map[string]any{"type": kind, "timestamp": ts, "message": map[string]any{"role": kind, "content": content}}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

func TestTurnsOf(t *testing.T) {
	t.Run("prompt answer and tool call", func(t *testing.T) {
		got := turnsOf([]map[string]any{
			rec("user", "2026-01-01T10:00:00Z", "fix the bug", nil),
			rec("assistant", "2026-01-01T10:00:05Z", []any{
				map[string]any{"type": "thinking", "thinking": "secret thoughts"},
				map[string]any{"type": "text", "text": "Looking."},
				map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "go test ./..."}},
			}, nil),
		}, capsFull)
		require.Len(t, got, 3)
		assert.Equal(t, "user", got[0]["role"])
		assert.Equal(t, "Looking.", got[1]["text"])
		assert.Equal(t, "Bash", got[2]["tool"])
		assert.JSONEq(t, `{"command":"go test ./..."}`, got[2]["input"].(string))
		b, _ := json.Marshal(got)
		assert.NotContains(t, string(b), "secret thoughts")
	})
	t.Run("tool results meta and reminders are dropped", func(t *testing.T) {
		got := turnsOf([]map[string]any{
			rec("user", "2026-01-01T10:00:00Z", []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "OUTPUT"}}, nil),
			rec("user", "2026-01-01T10:00:01Z", "caveat", map[string]any{"isMeta": true}),
			rec("user", "2026-01-01T10:00:02Z", "<local-command-stdout>x</local-command-stdout>", nil),
			rec("user", "2026-01-01T10:00:03Z", []any{map[string]any{"type": "text", "text": "do it\n<system-reminder>noise</system-reminder>"}}, nil),
			{"type": "system", "timestamp": "2026-01-01T10:00:04Z"},
			{"type": "attachment", "timestamp": "2026-01-01T10:00:05Z"},
		}, capsFull)
		require.Len(t, got, 1)
		assert.Equal(t, "do it", got[0]["text"])
	})
	t.Run("failed tool call is flagged", func(t *testing.T) {
		got := turnsOf([]map[string]any{
			rec("assistant", "2026-01-01T10:00:00Z", []any{map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{}}}, nil),
			rec("user", "2026-01-01T10:00:01Z", []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "is_error": true, "content": "x"}}, nil),
		}, capsFull)
		require.Len(t, got, 1)
		assert.Equal(t, true, got[0]["error"])
	})
	t.Run("sidechain is marked", func(t *testing.T) {
		got := turnsOf([]map[string]any{rec("assistant", "2026-01-01T10:00:00Z", "hi", map[string]any{"isSidechain": true})}, capsFull)
		assert.Equal(t, true, got[0]["sidechain"])
	})
	t.Run("secrets in tool input stay valid JSON", func(t *testing.T) {
		got := turnsOf([]map[string]any{rec("assistant", "2026-01-01T10:00:00Z", []any{map[string]any{
			"type": "tool_use", "id": "t", "name": "Bash",
			"input": map[string]any{"command": "curl -H 'Authorization: Bearer abcdef123456' x", "api_key": "plain-value", "nested": map[string]any{"password": "pw"}},
		}}, nil)}, capsFull)
		blob := got[0]["input"].(string)
		for _, leak := range []string{"abcdef123456", "plain-value", `"pw"`} {
			assert.NotContains(t, blob, leak)
		}
		var in map[string]any
		require.NoError(t, json.Unmarshal([]byte(blob), &in))
		assert.Equal(t, "[REDACTED]", in["api_key"])
	})
	t.Run("fields are capped", func(t *testing.T) {
		got := turnsOf([]map[string]any{rec("user", "2026-01-01T10:00:00Z", strings.Repeat("x", capsFull.text+500), nil)}, capsFull)
		assert.True(t, strings.HasSuffix(got[0]["text"].(string), "…[truncated]"))
	})
}

type transcriptEnv struct {
	t     *testing.T
	cfg   Config
	main  string
	posts [][]byte
}

func newTranscriptEnv(t *testing.T) *transcriptEnv {
	e := &transcriptEnv{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != transcriptURLPath {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		e.posts = append(e.posts, b)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	e.cfg = testCfg(t, srv.URL)
	e.main = filepath.Join(t.TempDir(), "sess1.jsonl")
	return e
}

func (e *transcriptEnv) write(path string, recs []map[string]any, tail string) {
	require.NoError(e.t, os.MkdirAll(filepath.Dir(path), 0o755))
	var sb strings.Builder
	for _, r := range recs {
		b, _ := json.Marshal(r)
		sb.Write(b) //nolint:errcheck // strings.Builder never fails
		sb.WriteString("\n")
	}
	require.NoError(e.t, os.WriteFile(path, []byte(sb.String()+tail), 0o600))
}

func (e *transcriptEnv) send(event string) {
	e.sendSession(event, "sess1")
}

func (e *transcriptEnv) sendSession(event, id string) {
	p, _ := json.Marshal(map[string]any{"session_id": id, "hook_event_name": event, "transcript_path": e.main, "cwd": e.cfg.Cwd})
	SendTranscript(context.Background(), e.cfg, p)
}

func (e *transcriptEnv) last() map[string]any {
	zr, err := gzip.NewReader(strings.NewReader(string(e.posts[len(e.posts)-1])))
	require.NoError(e.t, err)
	raw, _ := io.ReadAll(zr)
	m, ok := decodeObject(raw)
	require.True(e.t, ok)
	return m
}

func TestSendTranscript(t *testing.T) {
	t.Run("runner host owns the transcript", func(t *testing.T) {
		e := newTranscriptEnv(t)
		e.write(e.main, []map[string]any{rec("assistant", "2026-01-01T10:00:30Z", "done", nil)}, "")
		t.Setenv("IAMHERO_RUNNER_SESSION_ID", "sess1")
		e.send("Stop")
		e.send("SubagentStop")
		require.Empty(t, e.posts)
		child := newTranscriptEnv(t)
		child.write(child.main, []map[string]any{rec("assistant", "2026-01-01T10:00:31Z", "nested", nil)}, "")
		child.sendSession("Stop", "nested")
		require.Len(t, child.posts, 1)
		require.Equal(t, "nested", child.last()["session_id"])
	})

	t.Run("main and subagent files merge in time order", func(t *testing.T) {
		e := newTranscriptEnv(t)
		e.write(e.main, []map[string]any{rec("user", "2026-01-01T10:00:00Z", "go", nil), rec("assistant", "2026-01-01T10:00:30Z", "done", nil)}, `{"half written`)
		e.write(filepath.Join(strings.TrimSuffix(e.main, ".jsonl"), "subagents", "agent-a1.jsonl"),
			[]map[string]any{rec("assistant", "2026-01-01T10:00:10Z", "sub work", map[string]any{"isSidechain": true})}, "")
		e.send("Stop")
		require.Len(t, e.posts, 1)
		body := e.last()
		assert.Equal(t, "sess1", body["session_id"])
		turns := body["turns"].([]any)
		texts := make([]string, 0, len(turns))
		for _, tu := range turns {
			texts = append(texts, tu.(map[string]any)["text"].(string))
		}
		assert.Equal(t, []string{"go", "sub work", "done"}, texts)
	})
	t.Run("unchanged files are not sent again", func(t *testing.T) {
		e := newTranscriptEnv(t)
		e.write(e.main, []map[string]any{rec("user", "2026-01-01T10:00:00Z", "go", nil)}, "")
		e.send("Stop")
		e.send("Stop")
		assert.Len(t, e.posts, 1)
		e.write(e.main, []map[string]any{rec("user", "2026-01-01T10:00:00Z", "go", nil), rec("user", "2026-01-01T10:01:00Z", "more", nil)}, "")
		e.send("Stop")
		require.Len(t, e.posts, 2)
		assert.Len(t, e.last()["turns"], 2)
	})
	t.Run("only stop events with a file are sent", func(t *testing.T) {
		e := newTranscriptEnv(t)
		e.write(e.main, []map[string]any{rec("user", "2026-01-01T10:00:00Z", "go", nil)}, "")
		e.send("PostToolUse")
		assert.Empty(t, e.posts)
		e.send("SubagentStop")
		assert.Len(t, e.posts, 1)
		e.main = "/nonexistent.jsonl"
		e.send("Stop")
		assert.Len(t, e.posts, 1)
	})
	t.Run("failed upload is retried", func(t *testing.T) {
		e := newTranscriptEnv(t)
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
		defer bad.Close()
		good := e.cfg.BaseURL
		e.cfg.BaseURL = bad.URL
		e.write(e.main, []map[string]any{rec("user", "2026-01-01T10:00:00Z", "go", nil)}, "")
		e.send("Stop")
		e.cfg.BaseURL = good
		e.send("Stop")
		assert.Len(t, e.posts, 1, "second attempt reaches the good server")
	})
	t.Run("only the newest turns are kept", func(t *testing.T) {
		e := newTranscriptEnv(t)
		var recs []map[string]any
		for i := 0; i < maxTurns+10; i++ {
			ts := fmt.Sprintf("2026-01-%02dT%02d:%02d:00Z", 1+i/1440, (i%1440)/60, i%60)
			recs = append(recs, rec("user", ts, fmt.Sprintf("m%d", i), nil))
		}
		e.write(e.main, recs, "")
		e.send("Stop")
		body := e.last()
		assert.Len(t, body["turns"], maxTurns)
		assert.EqualValues(t, json.Number("10"), body["dropped_turns"])
		assert.Equal(t, "m10", body["turns"].([]any)[0].(map[string]any)["text"])
	})
}
