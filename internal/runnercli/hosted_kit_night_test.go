//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

func TestHostedKit_WhatAnAutoRunGets(t *testing.T) {
	e := newCopyEnv(t)
	ran, _ := e.withRecipe("needs:\n  - name: DEMO_KEY\n    agent: true\nsettings:\n  model: opus\n")
	shared := filepath.Join(sharedGoCache(e.cfg.DataDir), "ab")
	require.NoError(t, os.MkdirAll(shared, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(shared, "x-a"), []byte("entry"), 0o600))
	r, folder := e.starts("DEMO-1")
	r.Secrets = map[string]string{"DEMO_KEY": sealFor(t, "planted-key-4711"), "OTHER": "sealed"}

	a := e.equips(r, folder)
	require.Equal(t, "setup DEMO-1 planted-key-4711", ran())
	require.Equal(t, []string{"DEMO_KEY=planted-key-4711"}, a.SecretEnv)
	require.Equal(t, []transport.TCPForward{{Name: "mongo", Port: 40123, Target: "127.0.0.1:40123"}}, a.Extra.Forwards)
	require.FileExists(t, filepath.Join(a.GoCache, "build", "ab", "x-a"), "a copy of the shared cache")
	require.FileExists(t, a.Extra.Settings)
	box, _, err := a.sandbox()
	require.NoError(t, err)
	_, err = transport.KeeperTransport(box, newUUID(), keeperBase(e.cfg.DataDir, r.ID))
	require.NoError(t, err, "a keeper takes a box with these mounts")
	require.Contains(t, taskArgs(r, folder, servicesNote(a.Extra.Forwards))[1], "mongo: $SANDBOX_FWD_MONGO")

	marks, err := e.pool.savedMarks(r.ID)
	require.NoError(t, err)
	require.Equal(t, "it is "+secretmark.Masked, secretmark.Mask("it is planted-key-4711", marks))
	saved, err := os.ReadFile(savedRecipesFile(e.cfg.DataDir, r.ID))
	require.NoError(t, err)
	require.NotContains(t, string(saved), "planted-key-4711")
	require.NotContains(t, string(saved), "OTHER")

	// The runner restarts; the session ends under the next one.
	id := e.session(r, folder)
	require.NoError(t, e.pool.closeOwn(t.Context(), r.ID))
	next := e.next()
	require.Equal(t, "setup DEMO-1 planted-key-4711", ran(), "the session waits for a Retry and keeps its services")
	require.DirExists(t, a.GoCache)
	require.NoError(t, next.cleanAndReport(proto.WithLeaseEpoch(t.Context(), 7), r.ID, id, true))
	require.Equal(t, "setup DEMO-1 planted-key-4711; teardown DEMO-1 planted-key-4711", ran())
	e.nothingLeft(r)
}

// The runner is told to stop while the teardown runs: the session stays saved,
// and the next runner finishes it.
func TestHostedKit_StoppedDuringTheTeardown(t *testing.T) {
	e := newCopyEnv(t)
	ran, _ := e.withRecipe("")
	r, folder := e.starts("DEMO-1")
	e.equips(r, folder)
	id := e.session(r, folder)
	e.pool.closeWork(t.Context(), r.ID, true)
	running := e.pool.ctx
	stopping, cancel := context.WithCancel(running)
	cancel()
	e.pool.ctx = stopping
	_, err := e.pool.cleanupCopies(t.Context(), r.ID, id, e.pool.copies(r.ID))
	e.pool.ctx = running
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran())
	require.NoError(t, e.pool.closeOwn(t.Context(), r.ID))

	e.mu.Lock()
	e.state = model.RunExited
	e.mu.Unlock()
	e.next().wg.Wait()
	require.Equal(t, model.RunCleaned, e.cleaned.State)
	require.NoDirExists(t, folder)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran())
}

// The agent can plant a program in the copy's git config: a Retry's hooks do
// not run it. A Retry that cannot stop the earlier services ends there, so
// that a later one, or the end of the session, still can.
func TestHostedKit_RetryAfterTheAgentWrote(t *testing.T) {
	e := newCopyEnv(t)
	planted := filepath.Join(t.TempDir(), "planted")
	ran, broken := e.withRecipe("check:\n  run: git -C $IAMHERO_FOLDER status\n")
	r, folder := e.starts("DEMO-1")
	e.equips(r, folder)
	run(t, folder, "config", "core.fsmonitor", "touch "+planted)
	require.NoError(t, os.WriteFile(broken, nil, 0o600))
	a := &AgentRun{Run: r, Workspace: folder, ConfigDir: e.loop.configDir(r.ID)}
	require.ErrorContains(t, e.loop.equipCopy(t.Context(), r, a), "stop the session's earlier test services")
	require.FileExists(t, savedRecipesFile(e.loop.Cfg.DataDir, r.ID))
	require.Equal(t, "setup DEMO-1", ran())
	require.NoError(t, os.Remove(broken))
	e.equips(r, folder)
	require.NoFileExists(t, planted)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1; setup DEMO-1", ran())
}

// After a loss of the agent the services start anew, the cache goes on. An
// agent that still runs keeps both.
func TestHostedKit_Retry(t *testing.T) {
	e := newCopyEnv(t)
	ran, _ := e.withRecipe("")
	r, folder := e.starts("DEMO-1")
	first := e.equips(r, folder)
	built := filepath.Join(first.GoCache, "build", "built")
	require.NoError(t, os.WriteFile(built, nil, 0o600))

	again := e.equips(r, folder)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1; setup DEMO-1", ran())
	require.Equal(t, first.Extra.Forwards, again.Extra.Forwards)
	require.FileExists(t, built)

	dir := filepath.Join(keeperBase(e.cfg.DataDir, r.ID), "1")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	info, err := json.Marshal(keeper.Info{Version: keeper.Version, KeeperPID: os.Getpid()})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keeper.json"), info, 0o600))
	again = e.equips(r, folder)
	require.Equal(t, "setup DEMO-1; teardown DEMO-1; setup DEMO-1", ran(), "nothing under a live agent is touched")
	require.Equal(t, first.Extra.Forwards, again.Extra.Forwards)
}

func TestHostedKit_FailedSetup(t *testing.T) {
	e := newCopyEnv(t)
	ran, _ := e.withRecipe("check:\n  run: echo no database; exit 3\n")
	r, _ := e.starts("DEMO-1")
	require.NoError(t, e.loop.workspace().releaseLeft())
	r.EndpointBase, r.EndpointKey = "https://model.example.com", "invented-key"
	e.loop.launchHosted(t.Context(), r)
	require.Contains(t, e.exited.Error, "no database")
	require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran())
	e.nothingLeft(r)
}

// A crash in the middle of a run, and a teardown that fails once.
func TestHostedKit_LeftByACrash(t *testing.T) {
	e := newCopyEnv(t)
	ran, broken := e.withRecipe("")
	r, folder := e.starts("DEMO-1")
	e.equips(r, folder)
	require.NoError(t, os.WriteFile(broken, nil, 0o600))
	e.next()
	require.Equal(t, "setup DEMO-1", ran())
	require.NoError(t, os.Remove(broken))
	e.next()
	require.Equal(t, "setup DEMO-1; teardown DEMO-1", ran())
	e.nothingLeft(r)
}

func TestSaveRecipes_OnlyForAgents(t *testing.T) {
	e := newCopyEnv(t)
	e.withRecipe("")
	for mode, saved := range map[string]bool{model.ModeAuto: true, model.ModeHandsOn: false, model.ModeTest: false} {
		r, _ := e.starts("DEMO-1")
		r.Mode = mode
		held, err := e.loop.workspace().heldBy(r.ID)
		require.NoError(t, err)
		quiet := func(string, *int) (*proto.ReportReply, error) { return &proto.ReportReply{}, nil }
		_, _, teardown, why := e.loop.prepareRecipes(t.Context(), t.Context(), r, e.loop.workspace(), foldersOf(held), quiet, zap.NewNop())
		require.Empty(t, why)
		_, err = os.Stat(savedRecipesFile(e.cfg.DataDir, r.ID))
		require.Equal(t, saved, err == nil, mode)
		teardown()
		require.NoDirExists(t, recipesDir(e.cfg.DataDir, r.ID))
		require.NoError(t, e.loop.workspace().releaseLeft())
	}
}

// A teardown runs git in the folder: what the agent planted there does not
// run, and a folder that cannot be made safe is not named to the hook. The hub
// is out of reach meanwhile, which does not stop the cleanup.
func TestHostedKit_TeardownAfterTheAgentWrote(t *testing.T) {
	for name, unsafe := range map[string]bool{"config": false, "config that stays": true} {
		t.Run(name, func(t *testing.T) {
			e := newCopyEnv(t)
			planted, seen := filepath.Join(t.TempDir(), "planted"), filepath.Join(t.TempDir(), "seen")
			e.withRecipe("")
			r, folder := e.starts("DEMO-1")
			e.equips(r, folder)
			hook := "teardown:\n  run: echo \"[$IAMHERO_FOLDER]\" > " + seen + "; git -C \"$IAMHERO_FOLDER\" status; true\n"
			snapshot := filepath.Join(recipesDir(e.loop.Cfg.DataDir, r.ID), filepath.Base(folder), RecipeDir, "run.yaml")
			require.NoError(t, os.Chmod(snapshot, 0o600))
			require.NoError(t, os.WriteFile(snapshot, []byte(hook), 0o600))
			id := e.session(r, folder)
			e.pool.closeWork(t.Context(), r.ID, true)
			run(t, folder, "config", "core.fsmonitor", "touch "+planted)
			want := "[" + folder + "]\n"
			if unsafe {
				require.NoError(t, os.Symlink("config", filepath.Join(folder, ".git", "link")))
				want = "[]\n"
			}
			lost, cancel := context.WithCancel(t.Context())
			cancel()
			_, err := e.pool.cleanupCopies(lost, r.ID, id, e.pool.copies(r.ID))
			require.NoError(t, err)
			got, err := os.ReadFile(seen)
			require.NoError(t, err)
			require.Equal(t, want, string(got))
			require.NoFileExists(t, planted)
			require.NoDirExists(t, recipesDir(e.loop.Cfg.DataDir, r.ID))
		})
	}
}
