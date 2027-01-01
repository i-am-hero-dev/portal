//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestHandsOn_StartWaitingExitClose(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	require.NoError(t, os.Mkdir(filepath.Join(home, ".claude"), 0o700))
	checkout := gitRepo(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	hub := &autoHub{run: &proto.Run{ID: runA, TaskKey: "HERO-9", Title: "Fix", Mode: model.ModeHandsOn, Repos: []string{"alice/portal"}}}
	fh := &fakeHerdr{seen: func() bool { return hub.reported(model.RunWaiting) }}
	l := newLoop(t, hub.mock(t))
	l.Beat = 5 * time.Millisecond
	l.Cfg.Repos = map[string]string{"alice/portal": checkout}
	l.Herdr = &Herdr{Run: fh.run}
	l.HerdrPoll = time.Millisecond
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })

	calls := fh.joined()
	require.Contains(t, calls, "herdr-app do space.new --name HERO-9 --folder "+l.Cfg.DataDir+"/runs/HERO-9/portal --argv [\"env\",\"-u\",\"CLAUDE_CONFIG_DIR\",\"claude\",\"--session-id\",")
	require.Contains(t, calls, `"--disallowedTools","Bash(git clone:*)","--permission-mode","default","--setting-sources","user"] --focus false --task You are working on the iamhero task HERO-9`, "the prompt is herdr's first message")
	require.Contains(t, calls, "hc get t7 --json")
	require.True(t, fh.closed, "the space is closed after claude is gone")
	var session bool
	for _, r := range hub.reports {
		session = session || len(r.SessionID) == 36
	}
	require.True(t, hub.reported(model.RunWaiting), "blocked in herdr = waiting for you")
	require.True(t, session, "the session id reached the hub")
	require.Zero(t, hub.handover, "hands-on: the owner hands over, not the runner")
}
