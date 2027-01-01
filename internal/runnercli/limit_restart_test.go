//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
	"iamhero.dev/internal/usagelimit"
	"iamhero.dev/pkg/utc"
)

// restartHub gives out its runs in turn and keeps the reports of each.
type restartHub struct {
	reviewHub
	queue []*proto.Run
	byRun map[string][]proto.Report
}

func (h *restartHub) lease(ctx context.Context) (*proto.Run, error) {
	h.mu.Lock()
	if len(h.queue) > 0 {
		r := h.queue[0]
		h.queue = h.queue[1:]
		h.mu.Unlock()
		return r, nil
	}
	h.mu.Unlock()
	sleepCtx(ctx, time.Minute)
	return nil, nil //nolint:nilnil // no run came
}

func (h *restartHub) report(ctx context.Context, id string, rep *proto.Report) (*proto.ReportReply, error) {
	h.mu.Lock()
	h.byRun[id] = append(h.byRun[id], *rep)
	h.mu.Unlock()
	return h.autoHub.report(ctx, id, rep)
}

func (h *restartHub) mock(t *testing.T) Transport {
	t.Helper()
	s := h.script(t)
	s.lease, s.report = h.lease, h.report
	return struct {
		*mocks.Transport
		*mocks.ReviewPoster
	}{hubMock(t, s), h.poster(t)}
}

func (h *restartHub) add(r *proto.Run) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.queue = append(h.queue, r)
}

func (h *restartHub) of(id string) []proto.Report {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]proto.Report(nil), h.byRun[id]...)
}

// A restart is asked for while a review waits three days for its reset. The review goes
// on in the same folder and session to its verdict, the runner takes work meanwhile, and
// it restarts after that.
func TestRestart_DuringAThreeDayReview(t *testing.T) {
	origin, checkout := github(t)
	sha := run(t, origin, "rev-parse", "HEAD")
	// The request lies beside the config: never beside that of this computer's own runner.
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
	synctest.Test(t, func(t *testing.T) {
		const other = "0123456789abcdef0123456a"
		hub := &restartHub{byRun: map[string][]proto.Report{}, queue: []*proto.Run{reviewRun(sha)}}
		l := newLoop(t, hub.mock(t), "true")
		l.Beat, l.Cfg.Repos = time.Minute, map[string]string{"alice/portal": checkout}
		began := utc.Now()
		reset := began.Add(72 * time.Hour)
		var starts []AgentRun
		var resumed time.Time
		l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
			starts = append(starts, *a)
			done := make(chan error, 1)
			if len(starts) == 1 {
				assert.NoError(t, os.WriteFile(filepath.Join(a.Workspace, "half-done.txt"), []byte("x"), 0o600))
				done <- &usagelimit.Stop{Said: "You've hit your weekly limit", ResetAt: reset}
				return done, func() {}, nil
			}
			resumed = utc.Now()
			assert.FileExists(t, filepath.Join(a.Workspace, "half-done.txt"), "the same folder")
			assert.NoError(t, os.WriteFile(filepath.Join(a.Workspace, reviewDirName, "findings.json"), []byte(`{"summary":"fine","findings":[]}`), 0o600))
			done <- nil
			return done, func() {}, nil
		}
		ended := make(chan error, 1)
		go func() { ended <- l.Leases(t.Context()) }()

		time.Sleep(time.Hour)
		require.NoError(t, RequestRestart(l.Cfg.DataDir))
		time.Sleep(time.Hour)
		require.False(t, l.testsBlocked(), "test jobs are taken too")
		hub.add(&proto.Run{ID: other, Mode: model.ModeTest, TaskKey: "DEMO-2"})
		time.Sleep(time.Hour)
		took := hub.of(other)
		require.NotEmpty(t, took, "the runner goes on taking work")
		require.Equal(t, model.RunCleaned, took[len(took)-1].State)

		time.Sleep(time.Until(reset.Add(-30 * time.Minute)))
		require.True(t, l.testsBlocked(), "the restart is near: no new work")
		require.ErrorIs(t, <-ended, ErrRestart)

		require.False(t, resumed.Before(reset))
		require.Len(t, starts, 2)
		assert.Equal(t, starts[0].SessionID, starts[1].SessionID)
		assert.Equal(t, afterLimit, starts[1].GoOn)
		require.Len(t, hub.verdicts, 1)
		assert.Equal(t, "ok", hub.verdicts[0].Verdict)
		exits := 0
		for _, rep := range hub.of(runA) {
			assert.Empty(t, rep.Error)
			if rep.State == model.RunExited {
				exits++
				assert.Zero(t, *rep.ExitCode)
			}
		}
		assert.Equal(t, 1, exits, "one attempt")
		assert.Zero(t, l.far)
		assert.Zero(t, l.parked)
	})
}
