//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// secretRecipe: setup copies the secret into marks (outside the run folder),
// so the test can see what the hook got.
func secretRecipe(t *testing.T, marks string) string {
	t.Helper()
	return commitRecipe(t, "needs: [STRIPE_TEST_KEY]\nsetup:\n  run: printf %s \"$STRIPE_TEST_KEY\" > \""+marks+"/seen\"\n")
}

func TestRun_HookGetsTheSecretAndItNeverLandsInTheRunFolder(t *testing.T) {
	keyEnv(t)
	marks := t.TempDir()
	checkout := secretRecipe(t, marks)
	hub := &scriptHub{runs: []*proto.Run{{
		ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"alice/portal"},
		Secrets: map[string]string{"STRIPE_TEST_KEY": sealFor(t, "sk_test_abc")},
	}}, folders: map[string]bool{}}
	l := newLoop(t, hub.mock(t), "sleep", "0.01")
	l.Cfg.Repos = map[string]string{"alice/portal": checkout}
	l.Cfg.NoGH = true
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })

	seen, err := os.ReadFile(filepath.Join(marks, "seen")) //nolint:gosec // test temp file
	require.NoError(t, err)
	require.Equal(t, "sk_test_abc", string(seen))
	require.NoError(t, filepath.WalkDir(l.Cfg.DataDir, func(p string, d os.DirEntry, werr error) error {
		require.NoError(t, werr)
		if !d.IsDir() {
			b, rerr := os.ReadFile(p) //nolint:gosec // test temp tree
			require.NoError(t, rerr)
			require.NotContains(t, string(b), "sk_test_abc", p)
		}
		return nil
	}))
}

func TestRun_MissingSecretFailsBeforeSetupNamingTheKey(t *testing.T) {
	keyEnv(t)
	marks := t.TempDir()
	checkout := secretRecipe(t, marks)
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"alice/portal"}}}, folders: map[string]bool{}}
	l := newLoop(t, hub.mock(t), "sleep", "0.01")
	l.Cfg.Repos = map[string]string{"alice/portal": checkout}
	l.Cfg.NoGH = true
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })

	require.NotContains(t, hub.states(), model.RunRunning)
	require.NoFileExists(t, filepath.Join(marks, "seen"), "setup never ran")
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Len(t, hub.errs, 1)
	require.Contains(t, hub.errs[0], "missing run secret STRIPE_TEST_KEY")
}
