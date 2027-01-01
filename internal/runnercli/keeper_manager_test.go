package runnercli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// TestManagerKeeper is also the host job for scripts/test-keeper-service.py.
// Its second invocation must reach the original shell and its in-memory value.
func TestManagerKeeper(t *testing.T) {
	dir := os.Getenv("IAMHERO_KEEPER_FIXTURE")
	if dir == "" {
		t.Skip("run with the disposable service fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := proto.Run{ID: "0123456789abcdef01234567", LeaseEpoch: 3}
	cfg := Config{DataDir: dir, KeeperSessions: true}
	journal := filepath.Join(keeperBase(dir, run.ID), "1")
	root, openErr := os.OpenRoot(dir)
	require.NoError(t, openErr)
	defer root.Close()
	const ready = "ready"
	sum := sha256.Sum256([]byte(dir))
	id := fmt.Sprintf("f17bb112-5b27-4764-973b-%x", sum[:6])
	docker := os.Getenv("IAMHERO_FIXTURE_DOCKER") == "1"
	var inner transport.Transport = transport.Local{Binary: "/bin/sh"}
	ws := filepath.Join(dir, "workspace")
	if docker {
		require.NoError(t, root.MkdirAll("workspace", 0o700))
		inner = transport.DockerSandbox{Sandbox: transport.Sandbox{Image: "alpine:latest", Binary: "/bin/sh", Workspace: transport.Workspace{HostPath: ws}}}
	}
	if _, statErr := root.Stat(ready); os.IsNotExist(statErr) {
		spec, sc, e := cfg.PrepareKeeper(filepath.Join(dir, "iamhero & test"), &run, id, ws, inner)
		require.NoError(t, e)
		k := sc.Keeper
		require.NotNil(t, k)
		k.Dir = journal
		reg, e := host.OpenRegistry(filepath.Join(dir, "keeper-registry"))
		require.NoError(t, e)
		require.NoError(t, reg.Save(host.Record{Spec: spec, Kept: true}))
		k.Linger = time.Second
		p, err := k.Start(ctx, []string{"-c", `echo "$$ $FIXTURE"; read -r msg; echo "$$ $msg"`},
			transport.CommandOpts{Env: []string{"FIXTURE=before"}}, transport.Stdio{})
		require.NoError(t, err)
		info, err := keeper.ReadInfo(journal)
		require.NoError(t, err)
		line, err := bufio.NewReader(p.Stdout()).ReadString('\n')
		require.NoError(t, err)
		var shell int
		_, scanErr := fmt.Sscanf(line, "%d before", &shell)
		require.NoError(t, scanErr)
		require.Positive(t, shell)
		require.Equal(t, fmt.Sprintf("%d before\n", shell), line)
		if docker {
			engine := transport.Engine{}
			ids, listErr := engine.KeptContainers(ctx, id)
			require.NoError(t, listErr)
			require.Len(t, ids, 1)
			require.NoError(t, root.WriteFile("container", []byte(ids[0]), 0o600))
		}
		require.NoError(t, root.WriteFile("shell", []byte(fmt.Sprint(shell)), 0o600))
		require.NoError(t, root.WriteFile(ready, []byte(fmt.Sprint(info.KeeperPID, info.AgentPID)), 0o600))
		<-ctx.Done()
		t.Fatal("service was not restarted")
	}
	info, err := keeper.ReadInfo(journal)
	require.NoError(t, err)
	identity, err := root.ReadFile(ready)
	require.NoError(t, err)
	require.Equal(t, string(identity), fmt.Sprint(info.KeeperPID, info.AgentPID))
	if docker {
		engine := transport.Engine{}
		ids, e := engine.KeptContainers(ctx, id)
		require.NoError(t, e)
		require.Len(t, ids, 1)
		defer func() { require.NoError(t, engine.RemoveKeptSandbox(ctx, id)) }()
		before, readErr := root.ReadFile("container")
		require.NoError(t, readErr)
		require.Equal(t, string(before), ids[0])
	}
	var beats atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(proto.LeaseHeader) == "3" {
			beats.Add(1)
		}
		_, _ = w.Write([]byte(`{"state":"running"}`))
	}))
	defer server.Close()
	owners, stop := reconcileKeepers(ctx, NewClient(server.URL, "paired"), &cfg, zap.NewNop())
	stop()
	require.Len(t, owners, 1)
	require.Equal(t, int32(1), beats.Load())
	p, err := transport.Reattach(ctx, journal, 0)
	require.NoError(t, err)
	defer func() { _ = p.Detach() }()
	require.GreaterOrEqual(t, p.Epoch(), int64(3))
	_, err = p.Stdin().Write([]byte("after\n"))
	require.NoError(t, err)
	shell, e := root.ReadFile("shell")
	require.NoError(t, e)
	lines := bufio.NewReader(p.Stdout())
	for _, message := range []string{"before", "after"} {
		line, err := lines.ReadString('\n')
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("%s %s\n", shell, message), line)
	}
	require.NoError(t, p.Wait())
	require.NoError(t, root.WriteFile("passed", identity, 0o600))
}

// launchd refuses a job file on a volume without owners, so it is never in the
// runner's data folder.
func TestWriteJobFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	path, err := writeJobFile("dev.iamhero.test", []string{"/usr/bin/env", "A=<b>&c"})
	require.NoError(t, err)
	defer os.RemoveAll(filepath.Dir(path))
	require.Equal(t, "/tmp", filepath.Dir(filepath.Dir(path)))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(body), "<string>dev.iamhero.test</string>")
	require.Contains(t, string(body), "<string>A=&lt;b&gt;&amp;c</string>")
}

// The agent of a runner that never comes back must not run for ever, and every
// restart or update of a runner is much shorter than that.
func TestManagerKeeper_EndsAnAgentLeftAlone(t *testing.T) {
	stop := errors.New("not started")
	var args []string
	k := ManagerKeeper("/opt/iamhero", filepath.Join(t.TempDir(), "1"))
	k.Launcher = func(_ context.Context, l transport.KeeperLaunch) (transport.StartedKeeper, error) {
		args = l.Args
		return transport.StartedKeeper{}, stop
	}
	k.Inner = transport.Local{Binary: "/bin/sh"}
	_, err := k.Start(t.Context(), []string{"-c", "true"}, transport.CommandOpts{}, transport.Stdio{})
	require.ErrorIs(t, err, stop)
	i := slices.Index(args, "-unattended")
	require.Positive(t, i, args)
	require.Equal(t, "24h0m0s", args[i+1])
}
