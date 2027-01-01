//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/testfiles"
)

// askingAgent speaks Claude Code's wire protocol. It prints everything it was
// started with, asks for a routine command, then for one no rule covers. At the
// end it says a credential it was never given, as if one had leaked to it.
const askingAgent = `#!/bin/sh
all=$( (env; printf '%s ' "$@") | tr -d '"\\' | tr '\n\t' '  ')
say() { printf '%s\n' "$1"; }
ask() { say "{\"type\":\"control_request\",\"request_id\":\"$1\",\"request\":{\"subtype\":\"can_use_tool\",\"tool_name\":\"Bash\",\"input\":{\"command\":\"$2\"},\"tool_use_id\":\"tu-$1\"}}"; }
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"initialize"'*)
      rid=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      say "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"$rid\"}}" ;;
    *control_response*req-1*)
      ask req-2 "make release" ;;
    *control_response*req-2*)
      b=$(printf '%s' "$line" | sed -n 's/.*"behavior":"\([a-z]*\)".*/\1/p')
      say "{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"continued after $b with planted-model-key-4711\"}" ;;
    *'"type":"user"'*)
      say "{\"type\":\"assistant\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"started with $all\"}]}}"
      ask req-1 "git status" ;;
  esac
done
`

type anyTask struct{}

func (anyTask) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	oid, err := bson.ObjectIDFromHex(id)
	return &taskmodel.Task{ID: oid}, err
}

type fixedRules []string

func (r fixedRules) ForTask(context.Context, string) (*model.RunDefault, error) {
	return &model.RunDefault{ApprovalRules: r}, nil
}

// approvalHub serves the runner API from the real services.
// lose, when set, names the exchanges whose reply never reaches the runner.
func approvalHub(t *testing.T, lose func(*proto.ApprovalExchange) bool, cmds service.SessionCommands, approvals service.SessionApprovals, rn *model.Runner, run string, epoch int64) *httptest.Server {
	events := service.SessionEvents{Runs: approvals.Runs, Store: cmds.Store.(*storage.SessionStore)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx := proto.WithLeaseEpoch(req.Context(), epoch)
		var out any
		var err error
		in := json.NewDecoder(req.Body)
		switch path.Base(req.URL.Path) {
		case "events":
			var b proto.SessionBatch
			if err = in.Decode(&b); err == nil {
				out, err = events.Ingest(ctx, rn, run, b)
			}
		case "commands":
			var q proto.CommandRequest
			if err = in.Decode(&q); err == nil {
				out, err = cmds.Exchange(ctx, rn, run, &q)
			}
		case "approval":
			var q proto.ApprovalExchange
			if err = in.Decode(&q); err == nil {
				out, err = approvals.Exchange(ctx, rn, run, &q)
				if lose != nil && lose(&q) {
					http.Error(w, "reply lost", http.StatusBadGateway)
					return
				}
			}
		default:
			out = proto.ReportReply{State: model.RunRunning}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err = json.NewEncoder(w).Encode(out); err != nil {
			t.Log(err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// asking is a runner with one session of askingAgent. restart is a new runner
// process taking the session over.
type asking struct {
	cfg     *Config
	pool    *keeperPool
	restart func()
}

// startAsking runs askingAgent for run in a real keeper process.
func startAsking(t *testing.T, hub, session string, run *proto.Run, log *zap.Logger) *asking {
	t.Helper()
	dir := processDir(t)
	binary, fake := filepath.Join(dir, "iamhero"), filepath.Join(dir, "claude")
	placeKeeper(t, binary)
	testfiles.WriteProgram(t, fake, []byte(askingAgent))

	cfg := &Config{DataDir: filepath.Join(dir, "data"), KeeperSessions: true}
	a := &asking{cfg: cfg}
	var stop func()
	open := func() {
		a.pool = &keeperPool{poll: testPoll}
		_, stop = openKeeperPool(t.Context(), NewClient(hub, "paired"), cfg, log, a.pool)
		a.pool.binary = binary
	}
	open()
	t.Cleanup(func() { stop() })
	work := filepath.Join(cfg.DataDir, "runs", run.ID)
	require.NoError(t, os.MkdirAll(work, 0o700))
	spec, sc, err := cfg.PrepareKeeper(binary, run, session, work, transport.Local{Binary: fake})
	require.NoError(t, err)
	setPermissions(&sc, run)
	endsAlone(&sc)
	require.NoError(t, a.pool.startSession(proto.WithLeaseEpoch(t.Context(), run.LeaseEpoch), run, &spec, &sc))
	a.restart = func() { stop(); open() }
	return a
}

func TestHostedAgentContinuesAfterAWebApproval(t *testing.T) {
	t.Parallel()
	const mcpToken, modelKey = "planted-mcp-token-4711", "planted-model-key-4711" //nolint:gosec // invented values the test looks for
	cmds, rn, r := commandFixture(t)
	r.SessionID = newUUID()
	require.NoError(t, cmds.Runs.(*storage.RunStorage).Set(t.Context(), rn.TenantID, r.ID, bson.D{{Key: "sessionID", Value: r.SessionID}}))
	store := cmds.Store.(*storage.SessionStore)
	approvals := service.SessionApprovals{Runs: cmds.Runs, Store: store, Tasks: anyTask{}, Rules: fixedRules{"allow Bash(git status*)"}}
	srv := approvalHub(t, nil, cmds, approvals, rn, r.ID.Hex(), r.LeaseEpoch)

	core, logs := observer.New(zap.DebugLevel)
	run := &proto.Run{ID: r.ID.Hex(), LeaseEpoch: r.LeaseEpoch, TaskKey: "DEMO-1", Title: "hello", MCPToken: mcpToken, EndpointBase: "https://example.com", EndpointKey: modelKey}
	runs := startAsking(t, srv.URL, r.SessionID, run, zap.New(core))

	get := func() *model.Run {
		fresh, e := cmds.Runs.Get(context.Background(), rn.TenantID, r.ID)
		require.NoError(t, e)
		return fresh
	}
	eventually(t, func() bool { return len(get().PendingApprovals()) == 1 }, 20*time.Second, 50*time.Millisecond)
	waiting := get()
	require.Equal(t, "req-2", waiting.PendingApprovals()[0].Request, "the rule settled the first request")
	require.Len(t, waiting.ApprovalLog, 1)
	require.Equal(t, model.ApprovedByRule, waiting.ApprovalLog[0].Via)
	spool := readTree(t, runs.cfg.DataDir)
	require.Contains(t, spool, "started with", "the agent's journal is in the searched folder")

	// The runner restarts: whatever it kept in memory is gone.
	runs.restart()

	person := actor.WithPerson(tenant.Set(t.Context(), rn.TenantID), "alice")
	require.NoError(t, approvals.AnswerOnWeb(person, service.WebAnswer{Run: run.ID, Handle: waiting.PendingApprovals()[0].Handle, Decision: model.Allow, Epoch: r.LeaseEpoch, IP: "203.0.113.7", Device: "Safari on iOS"}))
	clicked := time.Now()
	var stored string
	eventually(t, func() bool {
		page, e := store.SessionPage(tenant.Set(context.Background(), rn.TenantID), get(), service.SessionWindow, nil)
		require.NoError(t, e)
		raw, e := json.Marshal(page)
		require.NoError(t, e)
		stored = string(raw)
		return strings.Contains(stored, "continued after allow")
	}, 20*time.Second, 50*time.Millisecond)
	t.Logf("the agent went on %v after the click", time.Since(clicked))
	settled := get().ApprovalLog
	require.Len(t, settled, 2)
	require.Equal(t, []string{"alice", "203.0.113.7", "Safari on iOS"}, []string{settled[1].ActorID, settled[1].IP, settled[1].Device})

	text := ""
	for _, entry := range logs.All() {
		raw, e := json.Marshal(entry.ContextMap())
		require.NoError(t, e)
		text += entry.Message + string(raw)
	}
	require.Contains(t, stored, "continued after allow with [REDACTED]")
	eventually(t, func() bool { return !strings.Contains(readTree(t, runs.cfg.DataDir), modelKey) }, 20*time.Second, 100*time.Millisecond, "the journal goes with the finished session")
	for name, where := range map[string]string{"spool": spool, "log": text, "hub": stored} {
		require.NotContains(t, where, mcpToken, name)
		require.NotContains(t, where, modelKey, name)
	}
}

func readTree(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(p) //nolint:gosec // the test's own folder
		if errors.Is(err, fs.ErrNotExist) {
			return nil // the runner removes a finished session's files meanwhile
		}
		fmt.Fprintf(&b, "%s", raw)
		return err
	}))
	return b.String()
}
