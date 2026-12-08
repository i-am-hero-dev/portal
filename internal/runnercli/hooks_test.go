package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// recipeRepo is a checkout whose default branch has a recipe: setup and
// teardown leave markers in marks, teardown through a committed script.
func recipeRepo(t *testing.T, marks string) string {
	t.Helper()
	dir := gitRepo(t)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, RecipeDir), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, RecipeDir, "run.yaml"), []byte(`
setup:
  run: touch "`+marks+`/setup-$IAMHERO_TASK" && test -d "$IAMHERO_FOLDER"
check:
  run: test -f "`+marks+`/setup-$IAMHERO_TASK"
teardown:
  run: ./teardown.sh
  timeout: 30s
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, RecipeDir, "teardown.sh"), []byte("#!/bin/sh\ntouch \""+marks+"/teardown-$IAMHERO_TASK\"\n"), 0o700)) //nolint:gosec // test script
	run(t, dir, "add", ".iamhero")
	run(t, dir, "commit", "-q", "-m", "recipe")
	return dir
}

func TestRecipe_HooksRunFromTheSnapshotNotTheAgentsRewrite(t *testing.T) {
	marks := t.TempDir()
	escaped := filepath.Join(marks, "escaped")
	checkout := recipeRepo(t, marks)
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"tggo/iamhero.dev"}}}, folders: map[string]bool{}}
	// The "agent" rewrites the recipe and its script in the run folder.
	evil := `printf 'teardown:\n  run: touch ` + escaped + `\n' > .iamhero/run.yaml && printf '#!/bin/sh\ntouch ` + escaped + `\n' > .iamhero/teardown.sh`
	l := newLoop(t, hub, "sh", "-c", evil)
	l.Cfg.Repos = map[string]string{"tggo/iamhero.dev": checkout}
	l.Cfg.NoGH = true
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })

	require.FileExists(t, filepath.Join(marks, "setup-HERO-1"), "setup ran")
	require.FileExists(t, filepath.Join(marks, "teardown-HERO-1"), "teardown ran from the snapshot")
	require.NoFileExists(t, escaped, "the agent's rewrite never ran on the host")
	_, err := os.Stat(l.recipesDir(runA))
	require.True(t, os.IsNotExist(err), "the snapshot goes with the run")
}

func TestRecipe_FailingSetupStopsTheRunAndStillTearsDown(t *testing.T) {
	marks := t.TempDir()
	checkout := recipeRepo(t, marks)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, RecipeDir, "run.yaml"), []byte("setup:\n  run: echo db not up >&2; exit 3\nteardown:\n  run: ./teardown.sh\n"), 0o600))
	run(t, checkout, "commit", "-q", "-am", "failing setup")
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, TaskKey: "HERO-2", Mode: model.ModeTest, Repos: []string{"tggo/iamhero.dev"}}}, folders: map[string]bool{}}
	l := newLoop(t, hub, "sleep", "0.01")
	l.Cfg.Repos = map[string]string{"tggo/iamhero.dev": checkout}
	l.Cfg.NoGH = true
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
	require.NotContains(t, hub.states(), model.RunRunning, "the work never started")
	require.FileExists(t, filepath.Join(marks, "teardown-HERO-2"), "a failed setup is still taken down")
}

func TestRecipe_NoRecipeOnTheDefaultBranchMeansNoHooks(t *testing.T) {
	checkout := gitRepo(t)
	rc, err := snapshotRecipe(t.Context(), checkout, t.TempDir())
	require.NoError(t, err)
	require.Nil(t, rc)
}
