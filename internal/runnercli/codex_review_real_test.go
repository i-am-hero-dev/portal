//go:build night

package runnercli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A real Codex, with a scripted model, reads and judges each subtask through the
// hub's MCP. Its token reaches the hub only: no event, file or command line has it.
func TestHostedCodexReviewsAnEpic(t *testing.T) {
	if os.Getenv("IAMHERO_TEST_CODEX") != "1" {
		t.Skip("requires Codex and a user service manager")
	}
	dir, err := os.MkdirTemp(*codexTestDir, "ihr-")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	token := rand.Text()
	r := &proto.Run{
		ID: bson.NewObjectID().Hex(), LeaseEpoch: 3, Pipeline: model.CodexPipeline, TaskKey: "DEMO-1", Title: "epic", TaskData: "Subtasks to judge:\n- DEMO-2\n- DEMO-3",
		Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-2", "DEMO-3"}, MCPToken: token,
	}
	steps := []struct{ tool, args string }{
		{"get_task", `{"task_key":"DEMO-2"}`},
		{"review_task", `{"task_key":"DEMO-2"}`},
		{"get_task", `{"task_key":"DEMO-3"}`},
		{"review_task", `{"task_key":"DEMO-3"}`},
	}
	var mu sync.Mutex
	var calls []string
	var asked atomic.Int32
	var cleaned, cloned atomic.Bool
	var sent bytes.Buffer // everything the hub stores of the session
	mux := http.NewServeMux()
	mux.HandleFunc("/responses", func(w http.ResponseWriter, q *http.Request) {
		n := int(asked.Add(1))
		if n == 1 {
			body, _ := io.ReadAll(q.Body)
			assert.Contains(t, string(body), "- DEMO-3")
			_, serr := os.Stat(filepath.Join(dir, "runs", r.ID, "acme__shop", ".git"))
			cloned.Store(serr == nil)
		}
		if n > len(steps) {
			codexReply(w, "resp_end", map[string]any{"type": "message", "id": "msg_test", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "both judged", "annotations": []any{}}}})
			return
		}
		s := steps[n-1]
		codexReply(w, fmt.Sprint("resp_", n), map[string]any{"type": "function_call", "id": fmt.Sprint("fc_", n), "call_id": fmt.Sprint("call_", n), "namespace": "mcp__iamhero", "name": s.tool, "arguments": s.args, "status": "completed"})
	})
	mux.HandleFunc("/mcp", fakeMCP(t, token, func(call string) bool {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, call)
		return false
	}))
	mux.HandleFunc("/", func(w http.ResponseWriter, q *http.Request) {
		raw, _ := io.ReadAll(q.Body)
		mu.Lock()
		_, _ = sent.Write(raw)
		mu.Unlock()
		var out any
		switch q.URL.Path {
		case fmt.Sprintf(proto.PathSessionApprovalFmt, r.ID):
			out = proto.ApprovalReply{}
		case fmt.Sprintf(proto.PathSessionEventsFmt, r.ID):
			var b proto.SessionBatch
			assert.NoError(t, json.Unmarshal(raw, &b))
			ack := proto.SessionAck{}
			if len(b.Events) > 0 {
				ack.Confirmed = b.Events[len(b.Events)-1].Seq
			}
			out = ack
		default:
			var rep proto.Report
			_ = json.Unmarshal(raw, &rep)
			if rep.State == model.RunCleaned {
				cleaned.Store(true)
			}
			out = proto.ReportReply{State: model.RunRunning}
		}
		assert.NoError(t, json.NewEncoder(w).Encode(out))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	home := filepath.Join(dir, "codex", "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), fmt.Appendf(nil, `model = "gpt-5.4"
model_provider = "test"
web_search = "disabled"
[model_providers.test]
name = "test"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
`, srv.URL), 0o600))
	instance, err := ensureCodex(ctx, dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, stopDaemon(context.WithoutCancel(ctx), "dev.iamhero.codex."+instance)) }()

	hub, log := NewClient(srv.URL, "paired"), zaptest.NewLogger(t)
	cfg := &Config{DataDir: dir, CodexSessions: true, Repos: map[string]string{"acme/shop": gitRepo(t)}}
	pool := &keeperPool{}
	_, release := openKeeperPool(ctx, hub, cfg, log, pool)
	defer release()
	l := &Loop{Hub: hub, Cfg: cfg, Log: log, Beat: time.Second, HubURL: srv.URL, keepers: pool}
	require.NoError(t, l.createHosted(proto.WithLeaseEpoch(ctx, r.LeaseEpoch), r))
	require.Empty(t, hub.serversOf(r.ID), "the runner forgets the token once the thread runs")
	eventually(t, func() bool { return asked.Load() > int32(len(steps)) }, 30*time.Second, 50*time.Millisecond)
	has := func(where string, b []byte) {
		if bytes.Contains(b, []byte(token)) {
			t.Errorf("the token is in %s", where)
		}
	}
	files := 0
	scan := func() {
		require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil //nolint:nilerr // the run's folder is being removed
			}
			if b, err := os.ReadFile(path); err == nil { //nolint:gosec // the test's own folder
				files++
				has(path, b)
			}
			return nil
		}))
	}
	scan()
	eventually(t, cleaned.Load, 20*time.Second, 50*time.Millisecond)
	scan()
	require.Positive(t, files)
	ps, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "command").Output()
	require.NoError(t, err)
	has("a command line", ps)
	mu.Lock()
	defer mu.Unlock()
	has("what the hub stores", sent.Bytes())
	require.True(t, strings.Contains(sent.String(), "both judged"))
	want := []string{"get_task DEMO-2", "review_task DEMO-2", "get_task DEMO-3", "review_task DEMO-3"}
	require.True(t, slices.Equal(want, calls), "%v", calls)
	require.True(t, cloned.Load(), "the code is there before the first message")
	require.NoDirExists(t, filepath.Join(dir, "runs", r.ID))
}
