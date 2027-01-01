package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// copyEnv is a runner with one repo: GitHub is a local bare repo, the hub
// writes down what it is told. Its test runs in parallel with the others.
type copyEnv struct {
	t      *testing.T
	loop   *Loop
	pool   *keeperPool
	cfg    *Config
	github string // the bare repo
	other  string // a clone of it, for commits of other people

	mu         sync.Mutex
	state      string // what the hub says of the run
	refuse     bool   // the hub gives no push token
	refusePR   bool   // the App may push and may not open a pull request
	merged     []proto.MergedBranch
	deliveries []proto.Delivery
	handovers  int
	noCommits  int               // hand-overs of a report alone
	files      map[string]string // attached to the task
	refuseFile bool              // the hub takes no file
	cleaned    proto.Report
	exited     proto.Report
}

func newCopyEnv(t *testing.T) *copyEnv {
	t.Helper()
	t.Parallel()
	remote := t.TempDir()
	e := &copyEnv{t: t, github: filepath.Join(remote, "alice", "portal.git"), other: filepath.Join(remote, "other"), state: model.RunRunning}
	remoteAndClone.copyTo(t, remote)
	run(t, e.other, "remote", "set-url", "origin", e.github)

	srv := httptest.NewServer(http.HandlerFunc(e.answer))
	t.Cleanup(srv.Close)
	e.cfg = &Config{DataDir: t.TempDir(), KeeperSessions: true, NoGH: true, MaxRuns: 2, github: "file://" + remote + "/", claudeDir: t.TempDir()}
	e.pool = &keeperPool{}
	hub := NewClient(srv.URL, "fixture")
	e.loop = &Loop{keepers: e.pool, Hub: hub, Cfg: e.cfg, Log: zap.NewNop(), Beat: time.Minute}
	e.pool.ws = e.loop.workspace()
	_, stop := openKeeperPool(t.Context(), hub, e.cfg, zap.NewNop(), e.pool)
	t.Cleanup(stop)
	return e
}

func (e *copyEnv) answer(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out any = struct{}{}
	in := json.NewDecoder(r.Body)
	switch path.Base(r.URL.Path) {
	case "report":
		var rep proto.Report
		_ = in.Decode(&rep)
		if rep.State == model.RunCleaned {
			e.cleaned = rep
		}
		if rep.State == model.RunExited {
			e.exited = rep
		}
		out = proto.ReportReply{State: e.state}
	case "push-token", "pull-token":
		if e.refuse && path.Base(r.URL.Path) == "push-token" {
			http.Error(w, "no access", http.StatusForbidden)
			return
		}
		out = proto.PushToken{Token: "planted"}
	case "open-pr":
		if e.refusePR {
			http.Error(w, "no permission", http.StatusForbidden)
			return
		}
		var q proto.OpenPRRequest
		_ = in.Decode(&q)
		out = proto.Delivery{Repo: q.Repo, Branch: q.Head, By: "app:iamhero", PRURL: "https://github.com/" + q.Repo + "/pull/7", PRNumber: 7}
	case "delivery":
		var d proto.Delivery
		_ = in.Decode(&d)
		e.deliveries = append(e.deliveries, d)
	case "handover":
		var q proto.Handover
		_ = in.Decode(&q)
		e.handovers++
		if q.NoCommits {
			e.noCommits++
		}
	case "files":
		if e.refuseFile {
			http.Error(w, "store is down", http.StatusBadGateway)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if e.files == nil {
			e.files = map[string]string{}
		}
		e.files[r.URL.Query().Get("name")] = string(body)
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (e *copyEnv) commit(dir, file string) string {
	e.t.Helper()
	return commitNamed(e.t, dir, file)
}

// starts prepares the folder of a new session on the task.
func (e *copyEnv) starts(task string) (r *proto.Run, folder string) {
	e.t.Helper()
	r = &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7, Mode: model.ModeAuto, TaskKey: task, Repos: []string{"alice/portal"}, MCPToken: "fixture", Merged: e.merged}
	folder, err := e.loop.hostedFolder(proto.WithLeaseEpoch(e.t.Context(), 7), r)
	require.NoError(e.t, err)
	require.Equal(e.t, filepath.Join(e.cfg.DataDir, "runs", task, "portal"), folder)
	return r, folder
}

// session saves the session of the run as its host does, with a conversation.
func (e *copyEnv) session(r *proto.Run, folder string) string {
	e.t.Helper()
	id := newUUID()
	spec, sc, err := e.cfg.PrepareKeeper(e.pool.binary, r, id, folder, transport.Local{})
	require.NoError(e.t, err)
	spec.Options["pipeline"] = keeperPipeline
	h, err := e.pool.openOwn(e.pool.ctx, r.ID, func(context.Context, string, string) (client.SessionConfig, error) { return sc, nil })
	require.NoError(e.t, err)
	_, err = h.Create(spec)
	require.NoError(e.t, err)
	config := filepath.Join(e.cfg.DataDir, "claude", r.ID)
	written(e.t)(folder, config, id)
	return id
}

func (e *copyEnv) ends(r *proto.Run, id string, finished bool) {
	e.t.Helper()
	e.pool.closeWork(proto.WithLeaseEpoch(e.t.Context(), 7), r.ID, finished)
	require.NoError(e.t, e.pool.cleanAndReport(proto.WithLeaseEpoch(e.t.Context(), 7), r.ID, id, finished))
}

func (e *copyEnv) onGitHub(branch string) string {
	e.t.Helper()
	return run(e.t, e.github, "rev-parse", branch)
}
