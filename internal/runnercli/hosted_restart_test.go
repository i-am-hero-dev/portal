package runnercli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/stretchr/testify/require"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestHostedCopy_AgentIsToldWhoDelivers(t *testing.T) {
	r := &proto.Run{ID: "0123456789abcdef01234567", Mode: model.ModeAuto, TaskKey: "DEMO-1", Repos: []string{"alice/portal"}}
	told := taskArgs(r, "/data/runs/DEMO-1/portal", "")[1]
	require.Contains(t, told, "Do not push")
	require.Contains(t, told, "into /data/runs/DEMO-1/portal/hero-out.")
	require.Contains(t, told, "report_progress")
	told = taskArgs(r, "/data/runs/"+r.ID, "")[1]
	require.NotContains(t, told, "Do not push", "a session of an older runner is in a scratch folder")
	require.Contains(t, told, "into /data/runs/"+r.ID+".")
	r.Repos = []string{"alice/portal", "alice/api"}
	require.Contains(t, taskArgs(r, "/data/runs/DEMO-1", "")[1], "into /data/runs/DEMO-1/portal/hero-out.")
	r.Orchestrator = true
	require.Empty(t, taskArgs(r, "/data/runs/"+r.ID, ""))
	r.Orchestrator = false
	r.Start = &proto.Start{Folder: "/srv/app"}
	require.Empty(t, taskArgs(r, "/srv/app", ""))
}

// The link leads out of the clone: the repository there is not touched.
func TestDisarmNested_StaysInTheClone(t *testing.T) {
	e := newCopyEnv(t)
	_, folder := e.starts("DEMO-1")
	outside := t.TempDir()
	run(t, outside, "init", "-q", "sub")
	run(t, folder, "update-index", "--add", "--cacheinfo", "160000,"+run(t, folder, "rev-parse", "HEAD")+",link/sub")
	require.NoError(t, os.Symlink(outside, filepath.Join(folder, "link")))
	require.Error(t, disarmNested(t.Context(), folder))
	require.DirExists(t, filepath.Join(outside, "sub", ".git"))
}

// The runner was updated between the agent's exit and the delivery.
func TestAgentGone_KeeperOfAnotherVersion(t *testing.T) {
	e := newCopyEnv(t)
	r, _ := e.starts("DEMO-1")
	dir := filepath.Join(keeperBase(e.cfg.DataDir, r.ID), "1")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	info, err := json.Marshal(keeper.Info{Version: keeper.Version + 1, KeeperPID: os.Getpid()})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keeper.json"), info, 0o600))
	require.False(t, allExited(e.cfg.DataDir, r.ID), "it may still run")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "exit.json"), []byte(`{"code":0}`), 0o600))
	require.NoError(t, e.pool.agentGone(t.Context(), r.ID))
}
