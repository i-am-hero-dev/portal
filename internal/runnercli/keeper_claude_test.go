//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// TestKeeperClaudeRestart uses the installed Docker images and model
// endpoint. Only the run lease and its event receiver are local fixtures.
func TestKeeperClaudeRestart(t *testing.T) {
	if os.Getenv("IAMHERO_KEEPER_CLAUDE") != "1" {
		t.Skip("requires an installed model endpoint and Claude")
	}
	dir, mkErr := os.MkdirTemp("/tmp", "ihc-")
	require.NoError(t, mkErr)
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, "iamhero")
	placeCLI(t, binary)
	cfg := &Config{DataDir: dir, KeeperSessions: true}
	log := zaptest.NewLogger(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	r := &proto.Run{ID: bson.NewObjectID().Hex(), TaskKey: "TEST-1", Pipeline: keeperPipeline, Mode: model.ModeAuto, LeaseEpoch: 3, MCPToken: "fixture", Title: "Do not use tools. Write a paragraph on why the sky is blue and end with the exact word SKYBLUE."}
	local := os.Getenv("IAMHERO_KEEPER_LOCAL") == "1"
	approval := local && os.Getenv("IAMHERO_KEEPER_APPROVAL") == "1"
	sid := newUUID()
	var exchange http.HandlerFunc
	if approval {
		exchange = approvalReceiver(t, r, sid)
	}
	var first atomic.Pointer[proto.SessionCommand]
	var ackLost, turned, exited, cleaned atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get(proto.LeaseHeader) != "3" {
			http.Error(w, "epoch", http.StatusForbidden)
			return
		}
		if req.URL.Path == fmt.Sprintf(proto.PathSessionCommandsFmt, r.ID) {
			var q proto.CommandRequest
			if json.NewDecoder(req.Body).Decode(&q) != nil {
				http.Error(w, "command", 400)
				return
			}
			var reply proto.CommandReply
			switch q.Op {
			case proto.CommandOpen:
				first.Store(&proto.SessionCommand{ID: r.ID, Keeper: q.Keeper, Text: r.Title, State: proto.CommandSending})
			case proto.CommandNext:
				reply.Command = first.Swap(nil)
				reply.Grant = reply.Command != nil
			}
			if err := json.NewEncoder(w).Encode(reply); err != nil {
				t.Error(err)
			}
			return
		}
		if exchange != nil && req.URL.Path == fmt.Sprintf(proto.PathSessionApprovalFmt, r.ID) {
			exchange(w, req)
			return
		}
		if req.URL.Path == fmt.Sprintf(proto.PathSessionEventsFmt, r.ID) {
			var b proto.SessionBatch
			if json.NewDecoder(req.Body).Decode(&b) != nil || len(b.Events) != 1 {
				http.Error(w, "bad batch", http.StatusBadRequest)
				return
			}
			e := &b.Events[0]
			t.Log("event", e.Seq, e.Kind)
			if e.Kind == agent.EventTurnEnd && e.Turn != nil && !e.Turn.IsError {
				turned.Store(true)
			}
			if e.Source != nil && ackLost.CompareAndSwap(false, true) {
				http.Error(w, "lost ack", http.StatusBadGateway)
				return
			}
			if err := json.NewEncoder(w).Encode(proto.SessionAck{Confirmed: b.LastSeq}); err != nil {
				t.Log(err)
			}
			return
		}
		var rep proto.Report
		if json.NewDecoder(req.Body).Decode(&rep) != nil {
			http.Error(w, "bad report", http.StatusBadRequest)
			return
		}
		if rep.State == model.RunExited {
			exited.Store(true)
		}
		if rep.State == model.RunCleaned {
			cleaned.Store(true)
		}
		if err := json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunRunning}); err != nil {
			t.Log(err)
		}
	}))
	defer srv.Close()
	hub := NewClient(srv.URL, "test")
	pool := &keeperPool{}
	_, stop := openKeeperPool(ctx, hub, cfg, log, pool)
	defer stop()
	pool.binary = binary
	loop := Loop{Cfg: cfg, Log: log, Hub: hub, HubURL: "https://iamhero.dev", keepers: pool, Beat: 20 * time.Second}

	lease := proto.WithLeaseEpoch(ctx, 3)

	if local {
		work := filepath.Join(dir, "runs", r.ID)
		require.NoError(t, os.MkdirAll(work, 0o700))
		spec, sc, e := cfg.PrepareKeeper(binary, r, sid, work, transport.Local{Binary: "claude"})
		require.NoError(t, e)
		ep, e := LoadHostEndpoint()
		require.NoError(t, e)
		sc.Env = []string{"ANTHROPIC_BASE_URL=" + ep.Base, "ANTHROPIC_AUTH_TOKEN=" + ep.Key, "CLAUDE_CONFIG_DIR=" + filepath.Join(dir, "config")}
		sc.ExtraArgs = []string{"--tools", "", "--setting-sources", "", "--strict-mcp-config", "--max-budget-usd", "1"}
		if approval {
			r.Title = "Use AskUserQuestion exactly once to ask which color to use, red or blue. If denied, reply blue and finish. No other tools."
			sc.ExtraArgs[1] = "AskUserQuestion"
		}
		sc.PermissionMode = "default"
		endsAlone(&sc)
		require.NoError(t, pool.startSession(lease, r, &spec, &sc))
	} else {
		require.NoError(t, loop.createHosted(lease, r))
	}
	reg, err := filepath.Glob(filepath.Join(dir, "keeper-registry", "*.json"))
	require.NoError(t, err)
	require.Len(t, reg, 1)
	id := filepath.Base(reg[0])
	id = id[:len(id)-len(".json")]
	engine := transport.Engine{}
	defer func() { require.NoError(t, engine.RemoveKeptSandbox(context.Background(), id)) }()
	before, err := engine.KeptContainers(ctx, id)
	require.NoError(t, err)
	if !local {
		require.NotEmpty(t, before)
	}
	var request, handle string
	if approval {
		session, e := pool.hostOf(r.ID).Get(id)
		require.NoError(t, e)
		eventually(t, func() bool { return len(session.Pending()) > 0 }, 35*time.Second, 100*time.Millisecond)
		request = session.Pending()[0].ID
		eventually(t, func() bool {
			reply, e := hub.SessionApprovals(lease, r.ID, &proto.ApprovalExchange{Op: proto.ApprovalList, Session: id})
			if e != nil || len(reply.Pending) != 1 || reply.Pending[0].Request != request {
				return false
			}
			handle = reply.Pending[0].Handle
			return true
		}, 10*time.Second, 100*time.Millisecond)
	}
	stop()
	require.False(t, turned.Load())
	pool = &keeperPool{}
	owners, release := openKeeperPool(ctx, hub, cfg, log, pool)
	defer release()
	require.Len(t, owners, 1)
	require.NoError(t, owners[0].problem)
	after, err := engine.KeptContainers(ctx, id)
	require.NoError(t, err)
	require.ElementsMatch(t, before, after)
	if approval {
		session, e := pool.hostOf(r.ID).Get(id)
		require.NoError(t, e)
		require.Len(t, session.Pending(), 1)
		require.Equal(t, request, session.Pending()[0].ID)
		_, e = hub.SessionApprovals(lease, r.ID, &proto.ApprovalExchange{Op: proto.ApprovalAnswer, Session: id, Handle: handle, Decision: proto.Deny})
		require.NoError(t, e)
	}
	eventually(t, func() bool { return cleaned.Load() || pool.active.Load() == 0 }, 80*time.Second, 100*time.Millisecond)
	require.True(t, turned.Load())
	require.True(t, ackLost.Load())
	require.True(t, exited.Load())
	require.True(t, cleaned.Load())
	if !local {
		// The owner can continue it by hand; the local variant writes its
		// conversation elsewhere, so nothing is kept there.
		require.FileExists(t, handoffPath(dir, id))
		require.DirExists(t, filepath.Join(dir, "runs", r.ID))
	}
}

// endsAlone bounds the keeper of a test. No cleanup runs when the test binary is killed,
// and a runner's own bound is a day. No test is away from its keeper for this long.
func endsAlone(sc *client.SessionConfig) {
	sc.Keeper.Unattended, sc.Keeper.Linger = 3*time.Minute, 30*time.Second
}
