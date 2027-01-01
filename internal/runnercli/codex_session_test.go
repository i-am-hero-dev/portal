//go:build night

package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"

	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// codexTestDir puts the data folder on another volume, as a runner may have it.
var codexTestDir = flag.String("codex-dir", "/tmp", "where the hosted Codex tests put their data folder")

// Run with a private CLI home, a local Responses endpoint and a real user service.
func TestHostedCodexRestart(t *testing.T) {
	if os.Getenv("IAMHERO_TEST_CODEX") != "1" {
		t.Skip("requires Codex, Docker and a user service manager")
	}
	dir, err := os.MkdirTemp(*codexTestDir, "ihx-")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/responses" {
			http.NotFound(w, q)
			return
		}
		if calls.Add(1) == 1 {
			body, e := io.ReadAll(q.Body)
			if e != nil || !bytes.Contains(body, []byte("criterion731")) {
				t.Error("missing task data")
			}
			args := `{"cmd":"printf x >> approval-result","sandbox_permissions":"require_escalated","justification":"test marker"}`
			codexReply(w, "resp_tool", map[string]any{"type": "function_call", "id": "fc_test", "call_id": "call_test", "name": "exec_command", "arguments": args, "status": "completed"})
			return
		}
		codexReply(w, "resp_end", map[string]any{"type": "message", "id": "msg_test", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "approved once", "annotations": []any{}}}})
	}))
	defer api.Close()
	home := filepath.Join(dir, "codex", "home")
	require.NoError(t, os.MkdirAll(home, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), fmt.Appendf(nil, `model = "gpt-6.2-sol"
model_provider = "test"
web_search = "disabled"
[model_providers.test]
name = "test"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
[features]
unified_exec = true
`, api.URL), 0600))
	instance, err := ensureCodex(ctx, dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, stopDaemon(ctx, "dev.iamhero.codex."+instance)) }()
	same, err := ensureCodex(ctx, dir)
	require.NoError(t, err)
	require.Equal(t, instance, same)
	r := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 3, Pipeline: model.CodexPipeline, Title: "test", TaskData: "criterion731"}
	sid := newUUID()
	receiver, readPage := sessionReceiver(t, r, sid)
	var gap, unsupported, cleaned, turn atomic.Bool
	var last atomic.Int64
	var usage atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get(proto.LeaseHeader) != "3" {
			t.Error("epoch")
			http.Error(w, "epoch", http.StatusForbidden)
			return
		}
		switch q.URL.Path {
		case fmt.Sprintf(proto.PathSessionApprovalFmt, r.ID):
			receiver(w, q)
			return
		case fmt.Sprintf(proto.PathSessionEventsFmt, r.ID):
			raw, e := io.ReadAll(q.Body)
			var b proto.SessionBatch
			if e != nil || json.Unmarshal(raw, &b) != nil || len(b.Events) != 1 {
				t.Error("bad batch")
				return
			}
			ev := b.Events[0]
			t.Log(ev.Seq, ev.Kind, ev.Err)
			if ev.Seq <= last.Swap(ev.Seq) || ev.Source != nil {
				t.Error("invalid host sequence")
			}
			if ev.Kind == "gap" && len(ev.Raw) == 0 {
				gap.Store(true)
			}
			if ev.Kind == "goal" && ev.Err == "unsupported" {
				unsupported.Store(true)
			}
			if ev.Turn != nil && ev.Turn.Text == "approved once" {
				turn.Store(true)
				usage.Store(b)
			}
			q.Body = io.NopCloser(bytes.NewReader(raw))
			receiver(w, q)
			return
		}
		var rep proto.Report
		if e := json.NewDecoder(q.Body).Decode(&rep); e != nil {
			t.Error(e)
		}
		if rep.State == model.RunCleaned {
			cleaned.Store(true)
		}
		if e := json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunRunning, CheckLiveGoal: rep.State == model.RunRunning}); e != nil {
			t.Error(e)
		}
	}))
	defer srv.Close()
	hub := NewClient(srv.URL, "test")
	cfg := &Config{DataDir: dir, CodexSessions: true}
	log := zaptest.NewLogger(t)
	lease := proto.WithLeaseEpoch(ctx, 3)
	bin, e := os.Executable()
	require.NoError(t, e)
	child := exec.CommandContext(ctx, bin, "-test.run=^TestCodexHostProcess$")
	child.Env = append(os.Environ(), "TEST_CODEX_HOST=1")
	data, err := json.Marshal(codexFixture{dir, srv.URL, sid, r.ID, instance})
	require.NoError(t, err)
	child.Stdin = bytes.NewReader(data)
	output, e := child.CombinedOutput()
	require.NoError(t, e, string(output))
	before := readPage()
	require.NotEmpty(t, before.Rows)
	var handle string
	eventually(t, func() bool {
		a, e := hub.SessionApprovals(lease, r.ID, &proto.ApprovalExchange{Op: proto.ApprovalList, Session: sid})
		if e != nil || len(a.Pending) != 1 {
			return false
		}
		handle = a.Pending[0].Handle
		return true
	}, 12*time.Second, 100*time.Millisecond)
	marker := filepath.Join(dir, "work", "approval-result")
	require.NoFileExists(t, marker)
	second := &keeperPool{}
	_, release := openKeeperPool(ctx, hub, cfg, log, second)
	defer release()
	require.Empty(t, second.host.LoadErrors())
	eventually(t, gap.Load, 5*time.Second, 50*time.Millisecond)
	_, err = hub.SessionApprovals(lease, r.ID, &proto.ApprovalExchange{Op: proto.ApprovalAnswer, Session: sid, Handle: handle, Decision: proto.Allow})
	require.NoError(t, err)
	eventually(t, cleaned.Load, 15*time.Second, 100*time.Millisecond)
	require.True(t, turn.Load())
	require.True(t, unsupported.Load())
	// Two requests of 12 tokens in and 3 out, at 2 and 10 USD per million.
	used, ok := usage.Load().(proto.SessionBatch)
	require.True(t, ok, "the turn came with what it used")
	require.False(t, used.CostPartial)
	require.Equal(t, []model.StepModel{{Model: "gpt-6.2-sol", In: 24, Out: 6, USD: used.Events[0].Turn.CostUSD}}, used.Usage)
	require.InDelta(t, 0.000108, used.Events[0].Turn.CostUSD, 1e-9)
	after := readPage()
	seen := map[int64]int{}
	gaps := 0
	for i := range after.Rows {
		row := &after.Rows[i]
		seen[row.Seq]++
		if row.Kind == "gap" {
			gaps++
		}
	}
	require.Equal(t, 1, gaps)
	for i := range before.Rows {
		require.Equal(t, 1, seen[before.Rows[i].Seq])
	}
	body, err := os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, "x", string(body))
}
func codexReply(w http.ResponseWriter, id string, item map[string]any) {
	w.Header().Set("Content-Type", "text/event-stream")
	write := func(kind string, fields map[string]any) {
		fields["type"] = kind
		data, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
	}
	write("response.created", map[string]any{"response": map[string]any{"id": id}})
	write("response.output_item.added", map[string]any{"output_index": 0, "item": item})
	write("response.output_item.done", map[string]any{"output_index": 0, "item": item})
	write("response.completed", map[string]any{"response": map[string]any{"id": id, "output": []any{item}, "usage": map[string]int{"input_tokens": 12, "output_tokens": 3, "total_tokens": 15}}})
}

type codexFixture struct{ Dir, Hub, Session, Run, Instance string }

// TestCodexHostProcess runs the pre-update host in a separate process.
func TestCodexHostProcess(t *testing.T) {
	if os.Getenv("TEST_CODEX_HOST") != "1" {
		t.Skip("child process only")
	}
	var fixture codexFixture
	require.NoError(t, json.NewDecoder(os.Stdin).Decode(&fixture))
	dir := fixture.Dir
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	hub := NewClient(fixture.Hub, "test")
	r := &proto.Run{ID: fixture.Run, LeaseEpoch: 3, Pipeline: model.CodexPipeline, Title: "test", TaskData: "criterion731"}
	sid := fixture.Session
	p := &keeperPool{}
	_, stop := openKeeperPool(ctx, hub, &Config{DataDir: dir, CodexSessions: true}, zaptest.NewLogger(t), p)
	defer stop()
	spec := KeeperSpec(r, sid)
	spec.Options["pipeline"] = model.CodexPipeline
	spec.Options["daemon"] = fixture.Instance
	spec.WorkDir = filepath.Join(dir, "work")
	require.NoError(t, os.MkdirAll(spec.WorkDir, 0700))
	require.NoError(t, os.MkdirAll(keeperBase(dir, r.ID), 0700))
	lease := proto.WithLeaseEpoch(ctx, 3)
	require.NoError(t, p.startSession(lease, r, &spec, nil))
	eventually(t, func() bool {
		a, e := hub.SessionApprovals(lease, r.ID, &proto.ApprovalExchange{Op: proto.ApprovalList, Session: sid})
		return e == nil && len(a.Pending) == 1
	}, 12*time.Second, 100*time.Millisecond)
}
