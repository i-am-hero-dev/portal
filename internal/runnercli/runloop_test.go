package runnercli

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// scriptHub hands out the given runs once, records every report and
// answers reports with cancel/gone when told to.
type scriptHub struct {
	hubNews
	mu      sync.Mutex
	runs    []*proto.Run
	reports []string
	folders map[string]bool
	cancel  bool
	gone    bool
	errs    []string // Error texts of the reports (HERO-166 tests)
}

// script is what the mock of this hub answers from.
func (h *scriptHub) script(t *testing.T) hubScript {
	t.Helper()
	listen(t, &h.hubNews, func() string { return last(h.states()) })
	return hubScript{lease: h.lease, report: h.report}
}

func (h *scriptHub) mock(t *testing.T) *mocks.Transport {
	t.Helper()
	return hubMock(t, h.script(t))
}

func (h *scriptHub) lease(ctx context.Context) (*proto.Run, error) {
	h.mu.Lock()
	if len(h.runs) > 0 {
		r := h.runs[0]
		h.runs = h.runs[1:]
		h.mu.Unlock()
		h.tell()
		return r, nil
	}
	h.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Millisecond):
	}
	return nil, nil
}

func (h *scriptHub) report(_ context.Context, _ string, rep *proto.Report) (*proto.ReportReply, error) {
	defer h.tell()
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
	return &Loop{
		Hub: hub, Cfg: &Config{DataDir: t.TempDir(), MaxRuns: 1, MinFreeGB: 1},
		Doctor: fakeDoctor(100, nil), Log: zap.NewNop(), Beat: 10 * time.Millisecond, TestCommand: cmd,
	}
}

// hubNews is the part of a test hub that wakes runUntil: the hub calls tell
// after the loop took a run from it or reported to it.
type hubNews struct {
	once sync.Once
	c    chan struct{}
}

func (n *hubNews) news() chan struct{} {
	n.once.Do(func() { n.c = make(chan struct{}, 1) }) // one unread signal is enough
	return n.c
}

func (n *hubNews) tell() {
	select {
	case n.news() <- struct{}{}:
	default:
	}
}

// runUntil runs the loop until cond holds, then stops it. It looks at cond
// each time the hub hears from the loop. A loop that ends by itself (it took a
// restart request) says nothing more: the test fails at once with its reason.
func runUntil(t *testing.T, l *Loop, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- l.Leases(ctx) }()
	v, ok := heardBy.Load(t)
	require.True(t, ok, "the hub of the test tells its news")
	hub := v.(heard)
	hung := time.After(time.Minute) // only for a loop that is stuck, also while it ends
	stuck := func(phase string) {
		t.Helper()
		require.FailNow(t, "the loop is stuck "+phase, "the hub heard last: %s\n%s", hub.last(), loopStacks())
	}
	for !cond() {
		select {
		case <-hub.news:
		case err := <-done:
			require.FailNow(t, "the loop ended before the test was through", "%v", err)
		case <-hung:
			// Not waiting for its end: a run that nothing stops would hold it.
			stuck("before the test was through")
		}
	}
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-hung:
		stuck("while it ends")
	}
}

// loopStacks is where all loops in this process and their runs are right now.
func loopStacks() string {
	buf := make([]byte, 4<<20)
	var at []string
	for one := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(one, ".(*Loop).") {
			at = append(at, one)
		}
	}
	return strings.Join(at, "\n\n")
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
	l := newLoop(t, hub.mock(t), "sleep", "0.05")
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
	l := newLoop(t, hub.mock(t), "sleep", "120") // longer than runUntil waits: only a kill ends it
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
}

func TestLoop_HubEndingTheRunKillsIt(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{{ID: runA, Mode: model.ModeTest}}, folders: map[string]bool{}, gone: true}
	l := newLoop(t, hub.mock(t), "sleep", "120")
	runUntil(t, l, func() bool { return last(hub.states()) == model.RunCleaned })
}

func TestLoop_RespectsMaxRunsAndRefusesUnknownRuns(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{
		{ID: "../../etc", Mode: model.ModeTest},
		{ID: runA, Mode: "bogus"},
		{ID: runA, Mode: model.ModeTest},
		{ID: "0123456789abcdef0123456a", Mode: model.ModeTest},
	}, folders: map[string]bool{}}
	l := newLoop(t, hub.mock(t), "sleep", "0.3")
	runUntil(t, l, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.runs) == 1 // the 4th waits while the 3rd runs (MaxRuns 1)
	})
	require.NotContains(t, hub.states(), "", "the bad id and the unknown mode got no reports")
	require.Equal(t, model.RunPreparing, hub.states()[0])
}

func TestLoop_ReloadsRepoBindingsBeforeARun(t *testing.T) {
	l := newLoop(t, (&scriptHub{folders: map[string]bool{}}).mock(t))
	l.Reload = func() (*Config, error) {
		return &Config{Repos: map[string]string{"a/b": "/x"}, NoGH: true, HerdrSession: "t", MaxRuns: 99}, nil
	}
	l.refresh()
	require.Equal(t, map[string]string{"a/b": "/x"}, l.Cfg.Repos)
	require.True(t, l.Cfg.NoGH)
	require.Equal(t, "t", l.Cfg.HerdrSession)
	require.Equal(t, 1, l.Cfg.MaxRuns, "limits are not reloaded")
}
