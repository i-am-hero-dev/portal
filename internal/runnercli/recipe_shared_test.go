package runnercli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// savedRun has the services of a repo running and its recipes saved, by this
// runner or by an older one: that gave the short name and did not write it down.
// A service is a folder; starting one that runs is fine, as with compose.
func savedRun(t *testing.T, data, services, id, repo string, old bool) {
	t.Helper()
	savedService(t, data, services, id, repo, repo, old)
}

func savedService(t *testing.T, data, services, id, repo, name string, old bool) {
	t.Helper()
	service := services + "/$IAMHERO_RUN-" + name
	r := &proto.Run{ID: id, TaskKey: "DEMO-1", Mode: model.ModeAuto}
	dir := filepath.Join(recipesDir(data, id), repo)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	yaml := "setup:\n  run: mkdir -p \"" + service + "\"\nteardown:\n  run: test ! -e \"" + service + "\" || rmdir \"" + service + "\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "run.yaml"), []byte(yaml), 0o600))
	rc, err := readRecipe(dir)
	require.NoError(t, err)
	rc.Repo, rc.Folder = "alice/"+repo, gitRepo(t)
	rc.Checkout = rc.Folder
	require.NoError(t, saveRecipes(data, r, []*Recipe{rc}))
	if old {
		rc.Services = "iamhero-" + id[:12]
		raw, err := os.ReadFile(savedRecipesFile(data, id))
		require.NoError(t, err)
		var saved map[string]any
		require.NoError(t, json.Unmarshal(raw, &saved))
		require.Contains(t, saved, "services")
		delete(saved, "services")
		raw, err = json.Marshal(saved)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(savedRecipesFile(data, id), raw, 0o600))
	}
	require.NoError(t, runHook(t.Context(), "setup", rc.Setup, setupTimeout, rc, r))
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

const (
	sameSecond1 = "6b15b5ac120000000000af01"
	sameSecond2 = "6b15b5ac120000000000af02"
	sameSecond3 = "6b15b5ac120000000000af03"
	shortName   = "iamhero-6b15b5ac1200"
)

// The runner is updated while sessions have test services: they are stopped by
// the name they were started with, and a run of this version keeps its own.
func TestTearDownSaved_ServicesOfAnOlderRunner(t *testing.T) {
	t.Parallel()
	services, data := t.TempDir(), t.TempDir()
	savedRun(t, data, services, sameSecond1, "portal", true)
	savedRun(t, data, services, sameSecond2, "portal", false)
	require.Equal(t, []string{shortName + "-portal", "iamhero-" + sameSecond2 + "-portal"}, names(t, services))

	require.NoError(t, tearDownSaved(data, sameSecond1, zap.NewNop()))
	require.Equal(t, []string{"iamhero-" + sameSecond2 + "-portal"}, names(t, services))
	require.NoError(t, tearDownSaved(data, sameSecond2, zap.NewNop()))
	require.Empty(t, names(t, services))
	require.Empty(t, names(t, filepath.Join(data, "recipes")))
}

// Runs of an older runner made in the same second share their services: those
// stay until the last run ends, also those that only an ended run knows.
func TestTearDownSaved_SharedShortName(t *testing.T) {
	t.Parallel()
	services, data := t.TempDir(), t.TempDir()
	savedRun(t, data, services, sameSecond1, "portal", true)
	savedRun(t, data, services, sameSecond2, "portal", true)
	savedRun(t, data, services, sameSecond3, "agents", true)
	all := []string{shortName + "-agents", shortName + "-portal"}

	require.NoError(t, tearDownSaved(data, sameSecond1, zap.NewNop()))
	require.Equal(t, all, names(t, services))
	require.NoFileExists(t, savedRecipesFile(data, sameSecond1))

	// The first one is retried by this version: its services are its own.
	savedRun(t, data, services, sameSecond1, "portal", false)
	require.NoError(t, tearDownSaved(data, sameSecond2, zap.NewNop()))
	require.Equal(t, []string{all[0], all[1], "iamhero-" + sameSecond1 + "-portal"}, names(t, services))

	require.NoError(t, tearDownSaved(data, sameSecond3, zap.NewNop()))
	require.Equal(t, []string{"iamhero-" + sameSecond1 + "-portal"}, names(t, services))
	require.Equal(t, []string{sameSecond1}, names(t, filepath.Join(data, "recipes")))
}

func TestTearDownSaved_SharedShortNameEndsAtOnce(t *testing.T) {
	t.Parallel()
	services, data := t.TempDir(), t.TempDir()
	ids := []string{sameSecond1, sameSecond2, sameSecond3}
	for _, id := range ids {
		savedRun(t, data, services, id, "portal", true)
	}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() { errs[i] = tearDownSaved(data, id, zap.NewNop()) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Empty(t, names(t, services))
	require.Empty(t, names(t, filepath.Join(data, "recipes")))
}

// What keeps one run from stopping its services does not keep those of another.
func TestTearDownSaved_SharedShortNameFaults(t *testing.T) {
	t.Parallel()
	t.Run("a run whose recipes are gone gets nothing", func(t *testing.T) {
		services, data := t.TempDir(), t.TempDir()
		savedRun(t, data, services, sameSecond1, "portal", true)
		savedRun(t, data, services, sameSecond2, "portal", true)
		require.NoError(t, os.RemoveAll(filepath.Join(recipesDir(data, sameSecond1), "portal")))
		require.NoError(t, tearDownSaved(data, sameSecond2, zap.NewNop()))
		require.Empty(t, names(t, services))
		require.NoDirExists(t, recipesDir(data, sameSecond2))
	})
	t.Run("but its services stay while its agent works", func(t *testing.T) {
		services, data := t.TempDir(), t.TempDir()
		savedRun(t, data, services, sameSecond1, "portal", true)
		savedRun(t, data, services, sameSecond2, "portal", true)
		require.NoError(t, os.WriteFile(savedRecipesFile(data, sameSecond1), nil, 0o600))
		dir := filepath.Join(keeperBase(data, sameSecond1), "1")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		info, err := json.Marshal(keeper.Info{Version: keeper.Version + 1, KeeperPID: os.Getpid()})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "keeper.json"), info, 0o600))
		require.ErrorContains(t, tearDownSaved(data, sameSecond2, zap.NewNop()), "may still use")
		require.Equal(t, []string{shortName + "-portal"}, names(t, services))
		require.FileExists(t, savedRecipesFile(data, sameSecond2))
	})
	t.Run("a failed teardown does not stop the others", func(t *testing.T) {
		services, data := t.TempDir(), t.TempDir()
		savedRun(t, data, services, sameSecond1, "agents", true)
		savedRun(t, data, services, sameSecond2, "portal", true)
		require.NoError(t, tearDownSaved(data, sameSecond1, zap.NewNop()))
		busy := filepath.Join(services, shortName+"-portal", "busy")
		require.NoError(t, os.WriteFile(busy, nil, 0o600))
		require.Error(t, tearDownSaved(data, sameSecond2, zap.NewNop()))
		require.Equal(t, []string{shortName + "-portal"}, names(t, services))
		require.NoError(t, os.Remove(busy))
		require.NoError(t, tearDownSaved(data, sameSecond2, zap.NewNop()))
		require.Empty(t, names(t, services))
	})
}

// Two snapshots of one repo can have different services. The one that cannot be
// stopped is reported and tried again; the one that was stopped is not.
func TestTearDownSaved_SharedShortNameOtherRecipe(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]string{"the ended run's service": "mongo", "the last run's service": "redis"} {
		t.Run(name, func(t *testing.T) {
			services, data := t.TempDir(), t.TempDir()
			savedService(t, data, services, sameSecond1, "portal", "mongo", true)
			savedService(t, data, services, sameSecond2, "portal", "redis", true)
			require.NoError(t, tearDownSaved(data, sameSecond1, zap.NewNop()))
			require.Len(t, names(t, services), 2)

			busy := filepath.Join(services, shortName+"-"+held, "busy")
			require.NoError(t, os.WriteFile(busy, nil, 0o600))
			require.ErrorContains(t, tearDownSaved(data, sameSecond2, zap.NewNop()), shortName+"-"+held)
			require.Equal(t, []string{shortName + "-" + held}, names(t, services))

			// Something of the same name as the stopped service is not touched.
			stopped := shortName + "-" + map[string]string{"mongo": "redis", "redis": "mongo"}[held]
			require.NoError(t, os.Mkdir(filepath.Join(services, stopped), 0o700))
			require.NoError(t, os.Remove(busy))
			require.NoError(t, tearDownSaved(data, sameSecond2, zap.NewNop()))
			require.Equal(t, []string{stopped}, names(t, services))
			require.Empty(t, names(t, filepath.Join(data, "recipes")))
		})
	}
}
