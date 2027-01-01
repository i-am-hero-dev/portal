//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// markersFail is a recipe whose check needs a file without conflict markers.
const markersFail = "check:\n  run: \"! grep -q '<<<<' $IAMHERO_FOLDER/shared.txt\"\n"

// The setup fails on the conflict: the agent starts without the services and is
// told so. The round after it has them.
func TestUnserved_TheAgentSolvesTheConflict(t *testing.T) {
	e := newCopyEnv(t)
	ran, _ := e.withRecipe(markersFail + "settings:\n  model: opus\n")
	e.round("shared.txt", "branch")
	e.mainMoves("shared.txt", "main")

	r, folder := e.starts("DEMO-1")
	a := e.equips(r, folder)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran(), "nothing of the setup stays")
	require.Empty(t, a.Extra.Forwards)
	require.Empty(t, a.Extra.Settings)
	require.Contains(t, e.note(folder), "there are conflicts")
	require.Contains(t, e.note(folder), unservedNote)
	id := e.session(r, folder)
	solved := e.writes(folder, "shared.txt", "both")
	e.ends(r, id, true)
	require.Equal(t, solved, e.onGitHub("hero/DEMO-1"))

	r, folder = e.starts("DEMO-1")
	a = e.equips(r, folder)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1; setup DEMO-1", ran())
	require.Len(t, a.Extra.Forwards, 1)
	require.NotEmpty(t, a.Extra.Settings)
	require.Empty(t, e.note(folder))
}

// A Retry after the agent has solved the conflict gets the services, and its
// prompt no longer says that they are missing.
func TestUnserved_RetryAfterTheConflict(t *testing.T) {
	e := newCopyEnv(t)
	e.withRecipe(markersFail)
	e.round("shared.txt", "branch")
	e.mainMoves("shared.txt", "main")
	r, folder := e.starts("DEMO-1")
	require.Empty(t, e.equips(r, folder).Extra.Forwards)
	e.writes(folder, "shared.txt", "both")
	require.Len(t, e.equips(r, folder).Extra.Forwards, 1)
	require.NotContains(t, e.note(folder), unservedNote)

	// Without an open merge a failing setup ends the start as before.
	require.NoError(t, os.WriteFile(filepath.Join(folder, "shared.txt"), []byte("<<<<"), 0o600))
	require.Error(t, e.loop.equipCopy(t.Context(), r, &AgentRun{Run: r, Workspace: folder, ConfigDir: e.loop.configDir(r.ID), Runtime: SandboxDocker}))
}

// An auto run only solves the conflict: nothing is verified, so nothing is
// delivered or handed over, and the solution waits for the next run.
func TestUnserved_AutoRun(t *testing.T) {
	t.Parallel()
	checkout, other := pushedBranch(t)
	e := &copyEnv{t: t, other: other}
	run(t, other, "push", "-q", "origin", e.writes(other, "shared.txt", "branch")+":refs/heads/hero/HERO-1")
	require.NoError(t, os.MkdirAll(filepath.Join(other, RecipeDir), 0o700))
	run(t, other, "checkout", "-q", "-B", "main", "origin/main")
	require.NoError(t, os.MkdirAll(filepath.Join(other, RecipeDir), 0o700))
	put(t, filepath.Join(other, RecipeDir, "run.yaml"), markersFail+"verify:\n  commands:\n    - \"false\"\n")
	run(t, other, "add", "-A")
	e.mainMoves("shared.txt", "main")

	hub := &autoHub{run: &proto.Run{
		ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, Repos: []string{"alice/portal"},
		MCPToken: "ihr_run", EndpointBase: "https://c.example", EndpointKey: "ck-12345678",
	}}
	l := newLoop(t, hub.mock(t))
	l.Cfg.Repos, l.Cfg.NoGH = map[string]string{"alice/portal": checkout}, true
	note, solved, starts := "", "", 0
	l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
		starts++
		note = a.Extra.BranchNote
		solved = e.writes(filepath.Join(a.Workspace, "portal"), "shared.txt", "both")
		done := make(chan error, 1)
		done <- nil
		return done, func() {}, nil
	}
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Equal(t, 1, starts)
	require.Contains(t, note, unservedNote+unservedAuto)
	require.Zero(t, hub.handover)
	require.Equal(t, solved, run(t, checkout, "rev-parse", "hero/HERO-1"), "the next run goes on from it")
	why := ""
	for _, r := range hub.reports {
		if r.State == model.RunExited {
			why = r.Error
		}
	}
	require.Contains(t, why, "run it again")
}

// Services that cannot be stopped at the start are stopped when the run ends,
// and until then nothing takes the run for one that is over.
func TestUnserved_TeardownFailsAtTheStart(t *testing.T) {
	e := newCopyEnv(t)
	ran, broken := e.withRecipe("check:\n  run: touch $(cat $IAMHERO_FOLDER/broken); exit 3\n")
	e.round("shared.txt", "branch")
	e.mainMoves("shared.txt", "main")
	r, folder := e.starts("DEMO-1")
	put(t, filepath.Join(folder, "broken"), broken)
	held, err := e.loop.workspace().heldBy(r.ID)
	require.NoError(t, err)
	quiet := func(string, *int) (*proto.ReportReply, error) { return &proto.ReportReply{}, nil }
	rcs, _, teardown, unserved, why := e.loop.recipesOrMerge(t.Context(), t.Context(), r, e.loop.workspace(), foldersOf(held), quiet, zap.NewNop())
	require.True(t, unserved, why)
	require.Empty(t, rcs)
	require.False(t, teardownFailed(e.cfg.DataDir, r.ID))
	require.FileExists(t, savedRecipesFile(e.cfg.DataDir, r.ID))

	teardown()
	require.True(t, teardownFailed(e.cfg.DataDir, r.ID), "still not: tried again later")
	require.NoError(t, os.Remove(broken))
	teardown()
	require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran())
	require.NoDirExists(t, recipesDir(e.cfg.DataDir, r.ID))
}

// A missing secret has nothing to do with the conflict: the run says which one.
func TestUnserved_MissingSecretEndsTheRun(t *testing.T) {
	e := newCopyEnv(t)
	e.withRecipe("needs:\n  - name: DEMO_KEY\n")
	e.round("shared.txt", "branch")
	e.mainMoves("shared.txt", "main")
	r, folder := e.starts("DEMO-1")
	err := e.loop.equipCopy(t.Context(), r, &AgentRun{Run: r, Workspace: folder, ConfigDir: e.loop.configDir(r.ID), Runtime: SandboxDocker})
	require.ErrorContains(t, err, "DEMO_KEY")
}

// A hands-on run has nothing written down for a later process, so its own process
// keeps what it could not stop and tries again when the session ends.
func TestUnserved_HandsOnTeardownFailsAtTheStart(t *testing.T) {
	for name, tt := range map[string]struct {
		breaks bool
		start  string // what ran before the agent starts
	}{
		"stopped at the start":    {false, "setup DEMO-1; teardown DEMO-1"},
		"not stopped, once again": {true, "setup DEMO-1"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			check := "exit 3"
			if tt.breaks {
				check = "touch $(cat $IAMHERO_FOLDER/broken); exit 3"
			}
			ran, broken := e.withRecipe("check:\n  run: " + check + "\n")
			e.round("shared.txt", "branch")
			e.mainMoves("shared.txt", "main")
			r, folder := e.starts("DEMO-1")
			r.Mode = model.ModeHandsOn
			put(t, filepath.Join(folder, "broken"), broken)
			held, err := e.loop.workspace().heldBy(r.ID)
			require.NoError(t, err)
			quiet := func(string, *int) (*proto.ReportReply, error) { return &proto.ReportReply{}, nil }
			rcs, _, end, unserved, why := e.loop.recipesOrMerge(t.Context(), t.Context(), r, e.loop.workspace(), foldersOf(held), quiet, zap.NewNop())
			require.True(t, unserved, why)
			require.Empty(t, rcs)
			require.Equal(t, tt.start, ran())

			if tt.breaks {
				require.NoError(t, os.Remove(broken))
			}
			end()
			require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran(), "stopped, and only once")
			require.NoDirExists(t, recipesDir(e.cfg.DataDir, r.ID))
		})
	}
}
