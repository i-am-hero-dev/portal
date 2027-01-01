package runnercli

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// endedSession is a hosted session whose agent has exited; talk writes its
// conversation (nil = there is none). It returns what the hub was told.
func endedSession(t *testing.T, talk func(work, config, session string)) (ws *Workspace, work, session string, cleaned proto.Report) {
	t.Helper()
	p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
		if rep.State == model.RunCleaned {
			cleaned = *rep
		}
		return proto.ReportReply{State: rep.State}, http.StatusOK
	})
	work, session = filepath.Join(cfg.DataDir, "runs", r.ID), newUUID()
	require.NoError(t, os.MkdirAll(work, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(work, "notes.md"), []byte("half done"), 0o600))
	spec, sc, err := cfg.PrepareKeeper(p.binary, r, session, work, transport.Local{})
	require.NoError(t, err)
	h, err := p.openOwn(p.ctx, r.ID, func(context.Context, string, string) (client.SessionConfig, error) { return sc, nil })
	require.NoError(t, err)
	_, err = h.Create(spec)
	require.NoError(t, err)
	config := filepath.Join(cfg.DataDir, "claude", r.ID)
	require.NoError(t, os.MkdirAll(config, 0o700))
	if talk != nil {
		talk(work, config, session)
	}
	require.NoError(t, p.cleanAndReport(proto.WithLeaseEpoch(t.Context(), 7), r.ID, session, true))
	require.NoDirExists(t, config, "the run's own config is gone")
	return &Workspace{Cfg: cfg, Now: utc.Now}, work, session, cleaned
}

// conversationOf is a session file as Claude writes it: its own records, a
// question and an answer.
func conversationOf(session string) string {
	return `{"type":"mode","mode":"normal","sessionId":"` + session + `"}
{"type":"user","sessionId":"` + session + `","message":{"role":"user","content":"which bird"}}
{"type":"assistant","sessionId":"` + session + `","message":{"role":"assistant","content":[{"type":"text","text":"a heron"}]}}
`
}

func written(t *testing.T) func(work, config, session string) {
	return func(work, config, session string) {
		dir := filepath.Join(config, "projects", projectDirName(work))
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(conversationOf(session)), 0o600))
	}
}

func TestHandoff_KeptThenOpened(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ws, work, session, cleaned := endedSession(t, written(t))
	require.Equal(t, work, cleaned.Folder, "the hub learns that it can be continued")

	login := t.TempDir()
	folder, release, err := ws.openHandoff("0123456789abcdef01234567", session, login)
	require.NoError(t, err)
	require.Equal(t, work, folder, "the paths in the conversation still work")
	require.FileExists(t, filepath.Join(folder, "notes.md"))
	real, err := filepath.EvalSymlinks(folder)
	require.NoError(t, err)
	require.True(t, haveSession(login, real, session), "on the login the owner picked")

	later := utc.Now().Add(2 * handoffKeep)
	require.Empty(t, ws.sweepHandoffs(later), "open now: never removed")
	require.NoError(t, release())
	require.Empty(t, ws.sweepHandoffs(utc.Now()))
	require.Len(t, ws.sweepHandoffs(later), 1)
	require.NoDirExists(t, work)
	_, _, err = ws.openHandoff("0123456789abcdef01234567", session, login)
	require.ErrorIs(t, err, errNoHandoff)
}

func TestHandoff_NothingKeptNothingOpened(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ws, work, session, cleaned := endedSession(t, nil)
	require.Equal(t, model.RunCleaned, cleaned.State)
	require.Empty(t, cleaned.Folder)
	require.NoDirExists(t, work)
	for _, id := range []string{session, newUUID()} {
		_, _, err := ws.openHandoff("0123456789abcdef01234567", id, t.TempDir())
		require.ErrorIs(t, err, errNoHandoff)
	}
	_, _, err := ws.openHandoff("0123456789abcdef01234567", "../../etc/passwd", t.TempDir())
	require.ErrorContains(t, err, "not a uuid")
}

// A conversation the agent replaced with a link is not read, and the session
// still ends.
func TestHandoff_PlantedConversation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	secret := filepath.Join(t.TempDir(), "id_rsa")
	require.NoError(t, os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600))
	_, work, _, cleaned := endedSession(t, func(work, config, session string) {
		dir := filepath.Join(config, "projects", projectDirName(work))
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.Symlink(secret, filepath.Join(dir, session+".jsonl")))
	})
	require.Equal(t, model.RunCleaned, cleaned.State)
	require.Empty(t, cleaned.Folder)
	require.NoDirExists(t, work)
}

// A repository the agent left must not run its program when the owner's claude
// asks git for the status.
func TestHandoff_AgentsGitRunsNothing(t *testing.T) {
	t.Parallel()
	for _, bare := range []bool{false, true} {
		folder, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
		git := func(args ...string) {
			out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", folder}, args...)...).CombinedOutput() //nolint:gosec // fixed arguments of this test
			require.NoError(t, err, string(out))
		}
		status := func() { _ = exec.CommandContext(t.Context(), "git", "-C", folder, "status").Run() }
		args := []string{"init", "-q"}
		if bare {
			args = append(args, "--bare")
		}
		git(args...)
		git("config", "core.fsmonitor", "touch "+ran+";false")
		if bare {
			git("config", "core.bare", "false")
			git("config", "core.worktree", folder)
		}
		status()
		require.FileExists(t, ran, "the trap works, bare=%v", bare)
		require.NoError(t, os.Remove(ran))
		require.NoError(t, disarmGit(folder))
		status()
		require.NoFileExists(t, ran, "bare=%v", bare)
	}
}
