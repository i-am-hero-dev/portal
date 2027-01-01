//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// A real Codex, with a scripted model, is asked again in one thread until a pass finds
// nothing, then for its verdict. One that it posts before is refused as the hub does,
// and the search goes on. Each turn brings the hub its own tokens only.
func TestHostedCodexReviewsInPasses(t *testing.T) {
	if os.Getenv("IAMHERO_TEST_CODEX") != "1" {
		t.Skip("requires Codex and a user service manager")
	}
	dir, err := os.MkdirTemp(*codexTestDir, "ihp-")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	repo := gitRepo(t)
	r := &proto.Run{
		ID: bson.NewObjectID().Hex(), LeaseEpoch: 3, Pipeline: model.CodexPipeline, TaskKey: "DEMO-1", Title: "a gate",
		Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: run(t, repo, "rev-parse", "HEAD"), MCPToken: "t",
	}
	answers := []string{found("the gate trusts the event"), "none", "posted"}
	var mu sync.Mutex
	var asked, turns, verdicts []string
	var code string // as the runner gave it to the hub
	var used []model.StepModel
	var cleaned atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", fakeMCP(t, "t", func(call string) bool {
		mu.Lock()
		defer mu.Unlock()
		verdicts = append(verdicts, call)
		return call != "review_task DEMO-1 "+code
	}))
	mux.HandleFunc("/responses", func(w http.ResponseWriter, q *http.Request) {
		body, _ := io.ReadAll(q.Body)
		mu.Lock()
		asked = append(asked, string(body))
		n, args := len(asked), `{"task_key":"DEMO-1"}`
		if n == 4 {
			args = fmt.Sprintf(`{"task_key":"DEMO-1","verdict_code":%q}`, code)
		}
		mu.Unlock()
		if n == 1 || n == 4 { // a verdict too early, and the one that was asked for
			codexReply(w, fmt.Sprint("resp_call_", n), map[string]any{"type": "function_call", "id": fmt.Sprint("fc_", n), "call_id": fmt.Sprint("call_", n), "namespace": "mcp__iamhero", "name": "review_task", "arguments": args, "status": "completed"})
			return
		}
		if n > 5 {
			t.Error("asked again after the verdict")
		}
		n = min(n-1, len(answers)) // 2, 3 and 5
		codexReply(w, fmt.Sprint("resp_", n), map[string]any{"type": "message", "id": fmt.Sprint("msg_", n), "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": answers[n-1], "annotations": []any{}}}})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, q *http.Request) {
		raw, _ := io.ReadAll(q.Body)
		var out any
		switch q.URL.Path {
		case fmt.Sprintf(proto.PathSessionApprovalFmt, r.ID):
			out = proto.ApprovalReply{}
		case fmt.Sprintf(proto.PathSessionEventsFmt, r.ID):
			var b proto.SessionBatch
			assert.NoError(t, json.Unmarshal(raw, &b))
			mu.Lock()
			for i := range b.Events {
				if b.Events[i].Turn != nil {
					turns = append(turns, b.Events[i].Turn.Text)
				}
			}
			used = append(used, b.Usage...)
			mu.Unlock()
			out = proto.SessionAck{Confirmed: b.LastSeq}
		default:
			var rep proto.Report
			_ = json.Unmarshal(raw, &rep)
			if rep.VerdictCode != "" {
				mu.Lock()
				code = rep.VerdictCode
				mu.Unlock()
			}
			cleaned.CompareAndSwap(false, rep.State == model.RunCleaned)
			out = proto.ReportReply{State: model.RunRunning}
		}
		assert.NoError(t, json.NewEncoder(w).Encode(out))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	home := filepath.Join(dir, "codex", "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), fmt.Appendf(nil, `model = "gpt-6.2-sol"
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
	cfg := &Config{DataDir: dir, CodexSessions: true, Repos: map[string]string{"acme/shop": repo}}
	pool := &keeperPool{}
	_, release := openKeeperPool(ctx, hub, cfg, log, pool)
	defer release()
	l := &Loop{Hub: hub, Cfg: cfg, Log: log, Beat: time.Second, HubURL: srv.URL, keepers: pool}
	require.NoError(t, l.createHosted(proto.WithLeaseEpoch(ctx, r.LeaseEpoch), r))
	eventually(t, cleaned.Load, 40*time.Second, 50*time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, answers, turns)
	require.Len(t, asked, 5, "the verdict was seen: no reminder")
	require.NotEmpty(t, code)
	require.Equal(t, []string{"review_task DEMO-1", "review_task DEMO-1 " + code}, verdicts, "one refused, one taken")
	require.Contains(t, asked[2], "NOT in this list")
	require.Contains(t, asked[2], "Do not post a verdict yet", "the same thread, with its first message")
	require.NotContains(t, asked[2], code)
	require.Contains(t, asked[3], "Passes: 1: 1 new, $0.00; 2: 0 new, $0.00")
	require.Contains(t, asked[3], code)
	require.Len(t, used, 3)
	for i, requests := range []int64{2, 1, 2} {
		require.Equal(t, 12*requests, used[i].In)
		require.Equal(t, 3*requests, used[i].Out)
	}
}
