package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// goneHub ends the run after a few "preparing" heartbeats, or refuses the
// very first report.
type goneHub struct {
	scriptHub
	mu        sync.Mutex
	preparing int
	failFirst bool
	states    []string
}

func (h *goneHub) Report(_ context.Context, _ string, rep *proto.Report) (*proto.ReportReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states = append(h.states, rep.State)
	if h.failFirst {
		return nil, errors.New("hub down")
	}
	if rep.State == model.RunPreparing {
		h.preparing++
		if h.preparing > 3 {
			return nil, ErrRunGone
		}
	}
	return &proto.ReportReply{State: rep.State}, nil
}

func (h *goneHub) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.states...)
}

// A slow setup (the recipe sleeps) keeps beating; when the hub ends the run
// meanwhile, the work never starts (HERO-180 review).
func TestWork_RunGoneWhilePreparingNeverStarts(t *testing.T) {
	marks := t.TempDir()
	checkout := recipeRepo(t, marks)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, RecipeDir, "run.yaml"), []byte("setup:\n  run: sleep 2\nteardown:\n  run: ./teardown.sh\n"), 0o600))
	run(t, checkout, "commit", "-q", "-am", "slow setup")
	hub := &goneHub{}
	l := newLoop(t, hub, "sh", "-c", "touch "+filepath.Join(marks, "worked"))
	l.Beat = 300 * time.Millisecond // the hub ends the run while setup sleeps
	l.Cfg.Repos = map[string]string{"tggo/iamhero.dev": checkout}
	l.Cfg.NoGH = true
	l.work(context.Background(), &proto.Run{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest, Repos: []string{"tggo/iamhero.dev"}})
	require.NotContains(t, hub.seen(), model.RunRunning)
	require.NoFileExists(t, filepath.Join(marks, "worked"), "the work never ran")
	require.FileExists(t, filepath.Join(marks, "teardown-HERO-1"), "what setup made is still taken down")
}

func TestWork_NoCleanedReportWhenTheFirstReportFailed(t *testing.T) {
	hub := &goneHub{failFirst: true}
	l := newLoop(t, hub, "true")
	done := make(chan struct{})
	go func() {
		l.work(context.Background(), &proto.Run{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("work did not return")
	}
	require.Equal(t, []string{model.RunPreparing}, hub.seen(), "no cleaned report for a run that never started")
}

func TestUnitFile_PathIsKeptOnReinstall(t *testing.T) {
	unit := unitFile("/home/x/.local/bin/iamhero", "/usr/local/bin:/usr/bin")
	m := unitPathRe.FindStringSubmatch(unit)
	require.Len(t, m, 2)
	require.Equal(t, "/usr/local/bin:/usr/bin", m[1])
}

// The systemd unit starts the short form `iamhero serve`.
func TestUnitFile_RunsServe(t *testing.T) {
	unit := unitFile("/home/x/.local/bin/iamhero", "/usr/bin")
	require.Contains(t, unit, "ExecStart=/home/x/.local/bin/iamhero serve\n")
}

// A unit or plist written with the older `runner serve` counts as the same
// definition, so install drains instead of cutting off a run.
func TestSameDefinition_OldCommandForm(t *testing.T) {
	want := Plist("/u/bin/iamhero", "/usr/bin")
	old := strings.Replace(want, newPlistArgs, oldPlistArgs, 1)
	require.NotEqual(t, want, old)
	require.True(t, sameDefinition(old, want, oldPlistArgs, newPlistArgs))
	require.False(t, sameDefinition(strings.Replace(old, "/usr/bin", "/bin", 1), want, oldPlistArgs, newPlistArgs))
	unit := unitFile("/h/iamhero", "/usr/bin")
	require.True(t, sameDefinition(strings.Replace(unit, " serve\n", " runner serve\n", 1), unit, " runner serve\n", " serve\n"))
}
