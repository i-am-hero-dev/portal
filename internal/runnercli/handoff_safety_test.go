package runnercli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

const (
	takerA = "0123456789abcdef0123456a"
	takerB = "0123456789abcdef0123456b"
)

// restart makes this look like a new runner process.
func restart(t *testing.T) {
	t.Helper()
	old := thisProcess
	thisProcess = newUUID()
	t.Cleanup(func() { thisProcess = old })
}

func unusable(session string) map[string]string {
	whole := conversationOf(session)
	lines := strings.SplitAfter(whole, "\n")
	return map[string]string{
		"empty":             "",
		"only metadata":     lines[0],
		"no answer":         lines[0] + lines[1],
		"cut off":           whole[:len(whole)-20],
		"cut after answer":  whole + `{"type":"user","sess`,
		"another session":   conversationOf(newUUID()),
		"a subagent's talk": strings.ReplaceAll(whole, `{"type"`, `{"isSidechain":true,"type"`),
		"empty messages":    strings.NewReplacer(`"which bird"`, `""`, `[{"type":"text","text":"a heron"}]`, `[]`).Replace(whole),
	}
}

func TestHandoff_UnusableConversationIsNotKept(t *testing.T) {
	for name := range unusable("") {
		t.Run(name, func(t *testing.T) {
			owner := t.TempDir()
			t.Setenv("CLAUDE_CONFIG_DIR", owner)
			_, work, _, cleaned := endedSession(t, func(work, config, session string) {
				dir := filepath.Join(config, "projects", projectDirName(work))
				require.NoError(t, os.MkdirAll(dir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(unusable(session)[name]), 0o600))
			})
			require.Equal(t, model.RunCleaned, cleaned.State, "the session still ends")
			require.Empty(t, cleaned.Folder, "the hub is not told that it can be continued")
			require.NoDirExists(t, work)
			left, err := filepath.Glob(filepath.Join(owner, "projects", "*", "*"))
			require.NoError(t, err)
			require.Empty(t, left, "nothing unusable reaches the owner's Claude folder")
		})
	}
}

// The login has its own copy, and that one is what claude opens.
func TestHandoff_UnusableConversationInTheLogin(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ws, work, session, _ := endedSession(t, written(t))
	real, err := filepath.EvalSymlinks(work)
	require.NoError(t, err)
	for name, text := range unusable(session) {
		login := t.TempDir()
		file := sessionFile(login, real, session)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
		require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
		_, _, err = ws.openHandoff(takerA, session, login)
		require.ErrorContains(t, err, "nothing was opened", name)
	}
	h, err := loadHandoff(ws.Cfg.DataDir, session)
	require.NoError(t, err)
	require.Empty(t, h.LiveRun, "a refused opening owns nothing")
}

// A was closed late, after B had opened the same session.
func TestHandoff_LateReleaseKeepsTheNextOwner(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ws, work, session, _ := endedSession(t, written(t))
	login := t.TempDir()
	_, releaseA, err := ws.openHandoff(takerA, session, login)
	require.NoError(t, err)
	_, releaseB, err := ws.openHandoff(takerB, session, login)
	require.NoError(t, err)
	require.NoError(t, releaseA())
	later := utc.Now().Add(2 * handoffKeep)
	require.Empty(t, ws.sweepHandoffs(later))
	require.DirExists(t, work, "B has it open")
	require.NoError(t, releaseB())
	require.Len(t, ws.sweepHandoffs(later), 1)
	require.NoDirExists(t, work)
}

// Whatever the order, an opening that succeeded still has its folder.
func TestHandoff_SweepAndOpenRace(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for i := range 8 {
		ws, work, session, _ := endedSession(t, written(t))
		login, later := t.TempDir(), utc.Now().Add(2*handoffKeep)
		var wg sync.WaitGroup
		var opened error
		wg.Add(2)
		go func() { defer wg.Done(); _, _, opened = ws.openHandoff(fmt.Sprintf("%024x", i+1), session, login) }()
		go func() { defer wg.Done(); ws.sweepHandoffs(later) }()
		wg.Wait()
		if opened == nil {
			require.DirExists(t, work)
		} else {
			require.ErrorIs(t, opened, errNoHandoff)
			require.NoDirExists(t, work)
		}
	}
}

// The runner died while the owner had the session open: nobody releases it.
func TestHandoff_OwnerOfADeadRunner(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ws, work, session, _ := endedSession(t, written(t))
	_, release, err := ws.openHandoff(takerA, session, t.TempDir())
	require.NoError(t, err)
	restart(t)
	h, err := loadHandoff(ws.Cfg.DataDir, session)
	require.NoError(t, err)
	h.Used = utc.Now().Add(-2 * handoffKeep)
	raw, err := json.Marshal(h)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(handoffPath(ws.Cfg.DataDir, session), raw, 0o600))
	require.Empty(t, ws.sweepHandoffs(utc.Now()), "it counts as used when the new runner first sees it")
	require.DirExists(t, work)
	h, err = loadHandoff(ws.Cfg.DataDir, session)
	require.NoError(t, err)
	require.Empty(t, h.LiveRun)
	require.NoError(t, release())
	require.Len(t, ws.sweepHandoffs(utc.Now().Add(2*handoffKeep)), 1)
}

// The runner died between the two renames, before or after the clean-up.
func TestHandoff_InterruptedMove(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for _, open := range []bool{true, false} {
		ws, work, session, _ := endedSession(t, written(t))
		data, run := ws.Cfg.DataDir, filepath.Base(work)
		secret := filepath.Join(data, "claude", run, "credentials.json")
		require.NoError(t, os.MkdirAll(filepath.Dir(secret), 0o700))
		require.NoError(t, os.WriteFile(secret, []byte("{}"), 0o600))
		h, err := loadHandoff(data, session)
		require.NoError(t, err)
		h.Moving, h.Process = true, thisProcess
		require.NoError(t, h.save(data, session))
		require.NoError(t, os.Rename(work, filepath.Join(data, "handoffs", session)))
		restart(t)
		if open {
			_, _, err = ws.openHandoff(takerA, session, t.TempDir())
			require.NoError(t, err)
		} else {
			require.Empty(t, ws.sweepHandoffs(utc.Now()))
		}
		require.FileExists(t, filepath.Join(work, "notes.md"))
		require.NoDirExists(t, filepath.Join(data, "handoffs", session))
		require.NoFileExists(t, secret, "the clean-up is finished too")
	}
}
