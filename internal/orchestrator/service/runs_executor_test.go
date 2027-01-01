package service_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// executor is a place of the project's executors.
func (w *world) executor(n int) string { return "executor-" + w.project.Hex() + "-" + strconv.Itoa(n) }

func TestStartExecutor_Limit(t *testing.T) {
	w, r := switchedOn(t)
	first, err := w.svc.StartExecutor(w.ctx, w.tasks["DEMO-2"], nil)
	require.NoError(t, err)
	w.runsOf(1, *first)
	w.slots = []string{w.executor(0)}
	r.execErr = runner.ErrRunLive
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-2"], nil)
	require.ErrorIs(t, err, runner.ErrRunLive, "one run per task")
	require.Len(t, w.wrote.added, 2)
	assert.Equal(t, []bson.ObjectID{w.wrote.added[1].RunID}, w.wrote.dropped, "a refused one is forgotten")
	r.execErr = nil
	second, err := w.svc.StartExecutor(w.ctx, w.tasks["DEMO-3"], nil)
	require.NoError(t, err)
	w.runsOf(2, *first, *second)
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-4"], nil)
	require.ErrorIs(t, err, orchestrator.ErrExecutors)
	assert.Contains(t, err.Error(), "the limit of the project is 2")
	assert.Equal(t, 2, w.state().Executors)

	w.runsOf(1, *second, *first) // the first one ended
	w.slots = []string{w.executor(1)}
	w.tasks["DEMO-4"].Assignment = &taskmodel.Assignment{SessionID: "s1", ExpiresAt: utc.Now().Add(time.Hour)}
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-4"], nil)
	require.ErrorContains(t, err, "handed to s1")
	w.tasks["DEMO-4"].Assignment = nil
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-4"], nil)
	require.NoError(t, err, "a run that ended gives its place back")
	assert.Equal(t, w.executor(0), r.tried[len(r.tried)-1])
	w.set.Paused = true
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-5"], nil)
	require.ErrorIs(t, err, orchestrator.ErrPaused)
}

// Another start of the same moment took the first place: the next one is tried, and
// when none is left the start is refused and forgotten.
func TestStartExecutor_AtTheSameMoment(t *testing.T) {
	w, r := switchedOn(t)
	r.taken = []string{w.executor(0)}
	run, err := w.svc.StartExecutor(w.ctx, w.tasks["DEMO-1"], nil)
	require.NoError(t, err)
	assert.Equal(t, []string{w.executor(0), w.executor(1)}, r.tried)
	assert.Equal(t, model.RoleExecutor, w.wrote.added[0].Role)
	assert.Equal(t, run.RunID, w.wrote.added[0].RunID)

	r.taken = append(r.taken, w.executor(1))
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-2"], nil)
	require.ErrorIs(t, err, orchestrator.ErrExecutors)
	assert.Equal(t, []bson.ObjectID{w.wrote.added[1].RunID}, w.wrote.dropped, "a refused one is forgotten")
}

// After the limit went down, a live run above it still counts, also for
// starts of the same moment.
func TestStartExecutor_LimitWentDown(t *testing.T) {
	w, r := switchedOn(t)
	w.set.Executors = 3
	w.slots = []string{w.executor(2), w.executor(3)} // two live ones have the places 3 and 4
	r.taken = []string{w.executor(0)}
	_, err := w.svc.StartExecutor(w.ctx, w.tasks["DEMO-1"], nil)
	require.ErrorIs(t, err, orchestrator.ErrExecutors)
	assert.Equal(t, []string{w.executor(0)}, r.tried, "room for one only")
}

// The caller's last check goes to the runner domain, which asks it before it stores the run.
func TestStartExecutor_PassesTheLastCheck(t *testing.T) {
	w, r := switchedOn(t)
	var asked bool
	r.lastCheck = func(may func(context.Context) error) error { return may(w.ctx) }
	_, err := w.svc.StartExecutor(w.ctx, w.tasks["DEMO-2"], func(context.Context) error { asked = true; return nil })
	require.NoError(t, err)
	assert.True(t, asked)
}
