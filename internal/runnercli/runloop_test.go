package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// scriptHub hands out the given runs once, records every report and
// answers reports with cancel/gone when told to.
type scriptHub struct {
	mu      sync.Mutex
	runs    []*proto.Run
	reports []string
	folders map[string]bool
	cancel  bool
	gone    bool
	errs    []string // Error texts of the reports (HERO-166 tests)
}

func (h *scriptHub) Hello(context.Context, *proto.Hello) (*proto.HelloResponse, error) {
	return &proto.HelloResponse{}, nil
}

func (h *scriptHub) Lease(ctx context.Context) (*proto.Run, error) {
	h.mu.Lock()
	if len(h.runs) > 0 {
		r := h.runs[0]
		h.runs = h.runs[1:]
		h.mu.Unlock()
		return r, nil
	}
	h.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Millisecond):
	}
	return nil, nil
}

func (h *scriptHub) Report(_ context.Context, _ string, rep *proto.Report) (*proto.ReportReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reports = append(h.reports, rep.State)
	if rep.Error != "" {
		h.errs = append(h.errs, rep.Error)
	}
	if rep.State == model.RunRunning {
		_, err := os.Stat(rep.Folder)
		h.folders[rep.Folder] = err == nil
	}
	if h.gone && rep.State == model.RunRunning && len(h.reports) > 2 {
		return nil, ErrRunGone
	}
	return &proto.ReportReply{Cancel: h.cancel && len(h.reports) > 2, State: rep.State}, nil
}

func (h *scriptHub) states() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.reports...)
}

const runA = "0123456789abcdef01234567"

func newLoop(t *testing.T, hub Transport, cmd ...string) *Loop {
	t.Helper()
	// Never the developer's keychain: endpoint lookups go to a temp file.
	t.Setenv("IAMHERO_RUNNER_TOKEN_FILE", filepath.Join(t.TempDir(), "token"))
	return &Loop{
		Hub: hub, Cfg: &Config{DataDir: t.TempDir(), MaxRuns: 1, MinFreeGB: 1},
		Doctor: fakeDoctor(100, nil), Log: zap.NewNop(), Beat: 10 * time.Millisecond, TestCommand: cmd,
	}
}

// runUntil runs the loop until cond holds (or 15 s), then stops it.
func runUntil(t *testing.T, l *Loop, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Leases(ctx) }()
	require.Eventually(t, cond, 15*time.Second, 5*time.Millisecond) // git and hooks are slow under a full parallel test run
	cancel()
	require.NoError(t, <-done)
}

// compact folds repeats of one state in a row into one: while a run is being
// prepared the loop re-reports "preparing" every beat, so a slow machine (CI)
// sends it several times before "running".
func compact(s []string) []string {
	var out []string
	for _, v := range s {
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}

func last(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

func TestLoop_TestRunGoesToCleanedAndRemovesTheFolder(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, TaskKey: "HERO-1", Mode: model.ModeTest}}, folders: map[string]bool{}}
	l := newLoop(t, hub, "sleep", "0.05")
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
	st := compact(hub.states())
	require.Equal(t, model.RunPreparing, st[0])
	require.Equal(t, model.RunRunning, st[1])
	require.Equal(t, model.RunExited, st[len(st)-2])
	for f, existed := range hub.folders {
		require.True(t, existed, "the folder existed while running")
		_, err := os.Stat(f)
		require.True(t, os.IsNotExist(err), "and is gone after cleanup")
	}
}

func TestLoop_StopFromTheHeartbeatKillsTheRun(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, Mode: model.ModeTest}}, folders: map[string]bool{}, cancel: true}
	l := newLoop(t, hub, "sleep", "30")
	start := time.Now()
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
	require.Less(t, time.Since(start), 5*time.Second, "sleep 30 was killed")
}

func TestLoop_HubEndingTheRunKillsIt(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, Mode: model.ModeTest}}, folders: map[string]bool{}, gone: true}
	l := newLoop(t, hub, "sleep", "30")
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
}

func TestLoop_RespectsMaxRunsAndRefusesUnknownRuns(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{
		{ID: "../../etc", Mode: model.ModeTest},
		{ID: runA, Mode: "bogus"},
		{ID: runA, Mode: model.ModeTest},
		{ID: "0123456789abcdef0123456a", Mode: model.ModeTest},
	}, folders: map[string]bool{}}
	l := newLoop(t, hub, "sleep", "0.3")
	runUntil(t, l, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.runs) == 1 // the 4th waits while the 3rd runs (MaxRuns 1)
	})
	require.NotContains(t, hub.states(), "", "the bad id and the unknown mode got no reports")
	require.Equal(t, model.RunPreparing, hub.states()[0])
}

func (h *scriptHub) PushToken(context.Context, string, string) (string, error) {
	return "", errors.New("no app")
}

func (h *scriptHub) OpenPR(context.Context, string, *proto.OpenPRRequest) (*proto.Delivery, error) {
	return nil, errors.New("no app")
}

func (h *scriptHub) Deliver(context.Context, string, *proto.Delivery) error { return nil }

func TestLoop_ReloadsRepoBindingsBeforeARun(t *testing.T) {
	l := newLoop(t, &scriptHub{folders: map[string]bool{}})
	l.Reload = func() (*Config, error) {
		return &Config{Repos: map[string]string{"a/b": "/x"}, NoGH: true, HerdrSession: "t", MaxRuns: 99}, nil
	}
	l.refresh()
	require.Equal(t, map[string]string{"a/b": "/x"}, l.Cfg.Repos)
	require.True(t, l.Cfg.NoGH)
	require.Equal(t, "t", l.Cfg.HerdrSession)
	require.Equal(t, 1, l.Cfg.MaxRuns, "limits are not reloaded")
}

func (h *scriptHub) Handover(context.Context, string) error { return nil }

func (h *scriptHub) AttachFile(context.Context, string, string, []byte) error { return nil }
