package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// liveOwn states the reads of a run of the orchestrator that is live.
func (w *world) liveOwn(run model.Run) {
	w.runsOf(1, run)
	w.read.last = &run
	w.live = &orchestrator.LiveRun{OwnerID: "alice", Tick: &runnermodel.Tick{ID: run.RunID, At: w.now()}}
}

// A start that failed otherwise than by a refusal may have stored the run: its record
// stays, so that it counts. The runner domain ends a run that got no workflow.
func TestStart_AFailedStartStaysRecorded(t *testing.T) {
	w, r := switchedOn(t)
	r.startErr, r.execErr = errors.New("no temporal"), errx.Internal("no temporal")
	_, err := w.svc.StartOwn(w.ctx, w.project, "event")
	require.ErrorContains(t, err, "no temporal")
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-2"], nil)
	require.ErrorContains(t, err, "no temporal")
	require.Len(t, w.wrote.added, 2)
	assert.Empty(t, w.wrote.dropped)
	w.runsOf(0, w.wrote.added...) // as stored; no run of them is live
	assert.Zero(t, w.state().Executors, "nothing is live")
	r.startErr = nil
	_, err = w.svc.StartOwn(w.ctx, w.project, "event")
	require.NoError(t, err)
}

// The owner can always end the run, also when its goal is gone.
func TestStopOwn(t *testing.T) {
	w, r := switchedOn(t)
	require.ErrorContains(t, w.svc.StopOwn(w.ctx, w.project), "no session of the orchestrator is live")
	first, err := w.svc.StartOwn(w.ctx, w.project, "event")
	require.NoError(t, err)
	w.liveOwn(*first)
	delete(w.tasks, "DEMO-1")
	agent := actor.Set(tenant.Set(context.Background(), "alice"), actor.Actor{ID: "k", Type: actor.TypeAgent})
	require.ErrorIs(t, w.svc.StopOwn(agent, w.project), orchestrator.ErrOwnerOnly)
	assert.Empty(t, r.stopped)
	require.NoError(t, w.svc.StopOwn(w.ctx, w.project))
	assert.Equal(t, first.RunID, r.stopped[0])
	assert.Equal(t, first.RunID, r.watched[0], "a run without its workflow is ended by it")
}

// What a crash between the run and its workflow left behind is mended by the
// next start, and a run of long ago is still the one that is live.
func TestStartOwn_MendsAndNamesAnOldRun(t *testing.T) {
	w, r := switchedOn(t)
	first, err := w.svc.StartOwn(w.ctx, w.project, "event")
	require.NoError(t, err)
	old := *first
	old.At = w.now().AddDate(0, 0, -40)
	w.liveOwn(old)
	_, err = w.svc.StartOwn(w.ctx, w.project, "event")
	require.ErrorIs(t, err, orchestrator.ErrRunning)
	assert.Contains(t, err.Error(), first.RunID.Hex())
	assert.Contains(t, r.watched, first.RunID)
	require.NoError(t, w.svc.StopOwn(w.ctx, w.project))
}
