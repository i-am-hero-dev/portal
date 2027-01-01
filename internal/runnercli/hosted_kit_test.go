package runnercli

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// withRecipe commits a recipe whose hooks write down that they ran, and
// returns how to read that. A file named broken fails them.
func (e *copyEnv) withRecipe(more string) (ran func() string, broken string) {
	e.t.Helper()
	marks := e.t.TempDir()
	log := filepath.Join(marks, "log")
	broken = filepath.Join(marks, "broken")
	hook := func(name string) string {
		return "test ! -e " + broken + " && echo " + name + " $IAMHERO_TASK $DEMO_KEY >> " + log
	}
	yaml := "setup:\n  run: " + hook("setup") + " && echo mongo=$IAMHERO_VM_HOST:40123 >> ${IAMHERO_FORWARDS:-/dev/null}\nteardown:\n  run: " + hook("teardown") + "\n" + more
	require.NoError(e.t, os.MkdirAll(filepath.Join(e.other, RecipeDir), 0o700))
	require.NoError(e.t, os.WriteFile(filepath.Join(e.other, RecipeDir, "run.yaml"), []byte(yaml), 0o600))
	run(e.t, e.other, "add", RecipeDir)
	e.commit(e.other, "recipe.txt")
	run(e.t, e.other, "push", "-q", "origin", "main")
	return func() string {
		raw, err := os.ReadFile(log) //nolint:gosec // written by the hooks above
		if err != nil {
			return ""
		}
		return strings.ReplaceAll(strings.TrimSpace(string(raw)), "\n", "; ")
	}, broken
}

func (e *copyEnv) equips(r *proto.Run, folder string) *AgentRun {
	e.t.Helper()
	a := &AgentRun{
		Run: r, Workspace: folder, ConfigDir: e.loop.configDir(r.ID), Runtime: SandboxDocker,
		Endpoint: HostEndpoint{Base: "https://model.example.com", Key: "k"}, HubURL: "https://hub.example.com",
	}
	require.NoError(e.t, e.loop.equipCopy(e.t.Context(), r, a))
	return a
}

// next is another runner process over the same data folder.
func (e *copyEnv) next() *keeperPool {
	e.t.Helper()
	next := &keeperPool{ws: e.loop.workspace()}
	_, stop := openKeeperPool(e.t.Context(), e.loop.Hub, e.cfg, zap.NewNop(), next)
	e.t.Cleanup(stop)
	<-next.dropLeft(e.cfg.DataDir, zap.NewNop())
	return next
}

func (e *copyEnv) nothingLeft(r *proto.Run) {
	e.t.Helper()
	for _, dir := range []string{recipesDir(e.cfg.DataDir, r.ID), runGoCacheDir(e.cfg.DataDir, r.ID), settingsDir(e.cfg.DataDir, r.ID)} {
		require.NoDirExists(e.t, dir)
	}
}
