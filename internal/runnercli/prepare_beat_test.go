package runnercli

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// goneHub ends the run at the first "preparing" heartbeat after the file
// goneOnce is there, or refuses the very first report.
type goneHub struct {
	scriptHub
	mu        sync.Mutex
	goneOnce  string
	failFirst bool
	states    []string
}

func (h *goneHub) mock(t *testing.T) *mocks.Transport {
	t.Helper()
	s := h.scriptHub.script(t)
	s.report = h.report
	return hubMock(t, s)
}

func (h *goneHub) report(_ context.Context, _ string, rep *proto.Report) (*proto.ReportReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states = append(h.states, rep.State)
	if h.failFirst {
		return nil, errors.New("hub down")
	}
	if rep.State == model.RunPreparing {
		if _, err := os.Stat(h.goneOnce); err == nil {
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

func TestWork_NoCleanedReportWhenTheFirstReportFailed(t *testing.T) {
	hub := &goneHub{failFirst: true}
	l := newLoop(t, hub.mock(t), "true")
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
