package runnercli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

func TestKeeperLauncherSelection(t *testing.T) {
	cfg := Config{DataDir: t.TempDir()}
	const run = "0123456789abcdef01234567"
	local := transport.Local{Binary: "claude"}
	require.Nil(t, cfg.KeeperFor("/bin/test", run, local))
	cfg.KeeperSessions = true
	require.NotNil(t, cfg.KeeperFor("/bin/test", run, local))
	require.NotNil(t, cfg.KeeperFor("/bin/test", run, transport.DockerSandbox{}))
	require.Nil(t, cfg.KeeperFor("/bin/test", run, transport.AppleSandbox{}))
	type custom struct{ transport.Local }
	require.Nil(t, cfg.KeeperFor("/bin/test", run, custom{}))
}

// versionHub keeps what the last report said.
type versionHub struct {
	run   string
	epoch int64
	step  string
}

// mock takes reports only.
func (h *versionHub) mock(t *testing.T) *mocks.Transport {
	t.Helper()
	m := mocks.NewTransport(t)
	m.EXPECT().Report(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.report).Maybe()
	return m
}

func (h *versionHub) report(ctx context.Context, id string, r *proto.Report) (*proto.ReportReply, error) {
	h.run, h.step = id, r.Step
	h.epoch, _ = proto.LeaseEpoch(ctx)
	return &proto.ReportReply{}, nil
}

func TestKeeperBeforeSweep(t *testing.T) {
	cfg := Config{DataDir: t.TempDir()}
	run := proto.Run{ID: "0123456789abcdef01234567", LeaseEpoch: 3}
	s := KeeperSpec(&run, "f17bb112-5b27-4764-973b-9ced8fb45182")
	folder := filepath.Join(cfg.DataDir, "runs", "shared")
	s.WorkDir = filepath.Join(folder, "repo")
	reg, err := host.OpenRegistry(filepath.Join(cfg.DataDir, "keeper-registry"))
	require.NoError(t, err)
	require.NoError(t, reg.Save(host.Record{Spec: s, Kept: true}))
	dir := filepath.Join(keeperBase(cfg.DataDir, run.ID), "1")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	write := func(v int) {
		b, e := json.Marshal(keeper.Info{Version: v, KeeperPID: os.Getpid()})
		require.NoError(t, e)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "keeper.json"), b, 0o600))
	}
	write(keeper.Version + 1)
	require.ErrorIs(t, checkKeeperVersion(cfg.DataDir, &s), keeper.ErrVersion)
	require.Equal(t, model.CheckWarn, keeperChecks(&cfg)[0].Level)
	hub := &versionHub{}
	owners, stop := reconcileKeepers(context.Background(), hub.mock(t), &cfg, zap.NewNop())
	require.Equal(t, run.ID, hub.run)
	require.Equal(t, run.LeaseEpoch, hub.epoch)
	require.Contains(t, hub.step, "needs attention")
	defer stop()
	require.True(t, keeperUsesFolder(cfg.DataDir, folder))
	require.False(t, keeperUsesFolder(cfg.DataDir, folder+"2"))
	const deadRun = "fedcba9876543210fedcba98"
	probe := func(_ context.Context, name string, args ...string) (string, error) {
		if name == "container" && args[0] == "ls" {
			return `[{"id":"live","configuration":{"labels":{"cag.sandbox":"iamhero-0123456789ab"}}},{"id":"dead","configuration":{"labels":{"cag.sandbox":"iamhero-fedcba987654"}}}]`, nil
		}
		return "", nil
	}
	require.Equal(t, []string{"container dead"}, sweepUnowned(context.Background(), probe, zap.NewNop(), []string{run.ID, deadRun}, owners))
	write(keeper.Version)
	require.Equal(t, keeperManager(), keeperChecks(&cfg)[0].Detail)
	s.WorkDir = ""
	require.NoError(t, reg.Save(host.Record{Spec: s, Kept: true}))
	require.False(t, keeperUsesFolder(cfg.DataDir, folder))
	require.True(t, keeperOwns(keeperInventory(cfg.DataDir), "", agentName(run.ID)))
	sameSecond := run.ID[:len(run.ID)-1] + "f"
	require.NotEqual(t, run.ID, sameSecond)
	require.False(t, keeperOwns(owners, "iamhero-verify-"+sameSecond+"-0a1b", agentName(sameSecond)))
	require.True(t, keeperOwns(owners, "", "iamhero-"+run.ID[:12]), "started by an older runner")
	require.NoError(t, os.Remove(filepath.Join(cfg.DataDir, "keeper-registry", s.ID+".json")))
	require.NoError(t, os.WriteFile(filepath.Join(keeperBase(cfg.DataDir, run.ID), "workspace"), []byte(folder), 0o600))
	require.True(t, keeperUsesFolder(cfg.DataDir, filepath.Join(folder, "repo")))
	require.False(t, keeperUsesFolder(cfg.DataDir, folder+"2"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "exit.json"), []byte("{}"), 0o600))
	require.False(t, keeperUsesFolder(cfg.DataDir, folder))
}

func TestKeeperInventoryErrorsStayScoped(t *testing.T) {
	data := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(data, "keepers"), nil, 0o600))
	owners := keeperInventory(data)
	require.NotEmpty(t, owners)
	require.False(t, keeperOwns(owners, "iamhero-verify-abcd", ""))
	require.False(t, keeperUsesFolder(data, filepath.Join(data, "runs", "unrelated")))
}

func TestKeeperDockerTransport(t *testing.T) {
	cfg := Config{KeeperSessions: true, DataDir: t.TempDir()}
	const run = "0123456789abcdef01234567"
	const id = "f17bb112-5b27-4764-973b-9ced8fb45182"
	box := transport.DockerSandbox{Sandbox: transport.Sandbox{Workspace: transport.Workspace{HostPath: t.TempDir()}, Image: "alpine:latest", Name: "shared"}}
	sc, err := cfg.KeeperConfig("/bin/test", run, id, box)
	require.NoError(t, err)
	require.Equal(t, sc.Transport, sc.Keeper.Inner)
	require.True(t, transport.CapabilitiesOf(sc.Transport, sc.WorkDir).Resume)
	require.Equal(t, "kept-"+id, sc.Transport.(transport.DockerSandbox).Sandbox.Name)
	require.Equal(t, "shared", box.Sandbox.Name)
	box.Sandbox.Workspace.HostPath = cfg.DataDir
	_, err = cfg.KeeperConfig("/bin/test", run, id, box)
	require.Error(t, err)
}

func TestKeeperUsesCapacityWithoutBlockingDrain(t *testing.T) {
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
	pool := &keeperPool{}
	pool.active.Store(1)
	l := &Loop{Cfg: &Config{DataDir: t.TempDir(), MaxRuns: 1}, keepers: pool, active: 1}
	require.NoError(t, RequestRestart(l.Cfg.DataDir))
	drain, done := l.draining()
	require.True(t, drain)
	require.False(t, done)
	l.active = 0
	require.NotEmpty(t, l.full())
	drain, done = l.draining()
	require.True(t, drain)
	require.True(t, done)
}

func keeperUsesFolder(data, path string) bool {
	return keeperProtects(keeperInventory(data), path)
}

func TestKeeperReplaySandboxCleanup(t *testing.T) {
	cfg := Config{KeeperSessions: true, DataDir: t.TempDir()}
	const id = "f17bb112-5b27-4764-973b-9ced8fb45182"
	sc, err := cfg.KeeperConfig("/bin/test", "0123456789abcdef01234567", id, replayDockerSandbox(t.TempDir()))
	require.NoError(t, err)
	// Down normalizes the sandbox before removing containers by name.
	box, err := sc.Transport.(transport.DockerSandbox).Sandbox.Normalize()
	require.NoError(t, err)
	require.Equal(t, "kept-"+id, box.Name)
	require.Equal(t, transport.NetNone, box.Network.Mode)
}
