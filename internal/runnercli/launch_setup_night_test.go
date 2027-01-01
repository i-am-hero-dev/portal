//go:build night

package runnercli

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// fakeEngine is a Docker daemon that has every image and no container.
func fakeEngine(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ihe-") // the path of a socket has to be short
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(dir, "d"))
	require.NoError(t, err)
	srv := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		answer := "[]"
		if strings.HasPrefix(q.URL.Path, "/images/") {
			answer = "{}"
		}
		_, _ = w.Write([]byte(answer))
	})}
	go func() { _ = srv.Serve(sock) }()
	t.Cleanup(func() { _ = srv.Close() })
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(dir, "d"))
}

// Docker cannot make the network of a review's box: that is before the agent exists.
func TestLaunchHosted_ASetupFailureIsTriedAgain(t *testing.T) {
	for name, c := range map[string]struct {
		broken   int32 // so many first launches find Docker broken
		stop     bool  // the hub stops the run after the first
		key      string
		launches int32
		started  int32 // launches that came to the start of the session
		reason   string
	}{
		"once":                        {broken: 1, launches: 2, started: 1, reason: "cancelled before first turn"},
		"twice":                       {broken: 2, launches: 2, reason: "docker network: the daemon is away"},
		"an endpoint that is refused": {key: "short", reason: "endpoint is refused"},
		"stopped in the minute":       {broken: 2, stop: true, launches: 1, reason: "docker network: the daemon is away"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeEngine(t)
			var launches, started atomic.Int32
			var ends []string
			var reason string
			p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
				switch rep.State {
				case model.RunRunning: // far enough for this test
					started.Add(1)
					return proto.ReportReply{State: rep.State, Cancel: true}, http.StatusOK
				case model.RunExited, model.RunCleaned:
					ends = append(ends, rep.State)
					reason += rep.Error
				}
				return proto.ReportReply{State: rep.State, Cancel: c.stop && launches.Load() > 0}, http.StatusOK
			})
			repo := gitRepo(t)
			cfg.Repos = map[string]string{"acme/shop": repo}
			r.Repos, r.ReviewTasks, r.ReviewModel = []string{"acme/shop"}, []string{"DEMO-1"}, "claude-sonnet-5-6"
			r.ReviewCommit, r.EndpointKey = run(t, repo, "rev-parse", "HEAD"), cmp.Or(c.key, "test-key-1")
			folder, left := filepath.Join(cfg.DataDir, "runs", r.ID), filepath.Join(keeperBase(cfg.DataDir, r.ID), "left")
			p.docker = func(_ context.Context, args ...string) (string, int, error) {
				if args[0] != "network" || args[1] != "create" {
					return "reached", 0, nil
				}
				assert.FileExists(t, filepath.Join(folder, model.ReviewPromptFile))
				assert.NoFileExists(t, left, "what the first launch left is gone")
				assert.NoError(t, os.WriteFile(left, nil, 0o600))
				if launches.Add(1) <= c.broken {
					return "the daemon is away", 1, nil
				}
				return "", 0, nil
			}
			l := Loop{keepers: p, Hub: p.hub, Cfg: cfg, Log: zap.NewNop(), HubURL: "https://example.com", Beat: 10 * time.Millisecond, again: 200 * time.Millisecond}
			l.launchHosted(t.Context(), r)
			assert.Equal(t, c.launches, launches.Load())
			assert.Equal(t, c.started, started.Load())
			assert.Equal(t, []string{model.RunExited, model.RunCleaned}, ends)
			assert.Contains(t, reason, c.reason)
			assert.NoDirExists(t, folder, "no clones are left")
		})
	}
}

// The folder of a Codex session cannot be made, and a minute later it can.
func TestCreateCodex_AFailedFolderIsTriedAgain(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ihs-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	base := filepath.Join(dir, "codex")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "home"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "instance-1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "current"), []byte("instance-1"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(base, "instance-1", filesRaised), nil, 0o600))
	sock, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(base, "instance-1", "rpc"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sock.Close() })

	hub := (&fakeHub{}).mock(t)
	repo := gitRepo(t)
	cfg := &Config{DataDir: dir, CodexSessions: true, Repos: map[string]string{"acme/shop": repo}}
	pool := &keeperPool{}
	_, release := openKeeperPool(t.Context(), NewClient("http://127.0.0.1:1", "test"), cfg, zap.NewNop(), pool)
	t.Cleanup(release)
	require.NoError(t, os.RemoveAll(filepath.Join(dir, "keepers")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keepers"), nil, 0o600)) // a file where the folder goes
	l := &Loop{Hub: hub, Cfg: cfg, Log: zap.NewNop(), Beat: time.Minute, HubURL: "https://example.com", keepers: pool, again: time.Millisecond}
	r := &proto.Run{ID: runA, LeaseEpoch: 1, Pipeline: model.CodexPipeline, TaskKey: "DEMO-1", MCPToken: "t", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: run(t, repo, "rev-parse", "HEAD")}
	tries := 0
	err = l.launchTwice(proto.WithLeaseEpoch(t.Context(), 1), r, func(ctx context.Context, r *proto.Run) error {
		tries++
		lerr := l.createCodex(ctx, r)
		if tries == 1 {
			require.ErrorIs(t, lerr, syscall.ENOTDIR)
			require.NoError(t, os.Remove(filepath.Join(dir, "keepers")))
		}
		return lerr
	})
	require.NoDirExists(t, filepath.Join(dir, "runs", runA), "its clones are gone")
	require.Equal(t, 2, tries)
	require.ErrorContains(t, err, "confirm keeper lease", "it came past its folder")
}
