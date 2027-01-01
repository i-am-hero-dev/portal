package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/project"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func (w *world) status() orchestrator.Status { return w.state().Status }

// told is what was spent at each notice that the work stops.
func (w *world) told() []float64 {
	var out []float64
	for _, n := range w.notices {
		if n.Kind == model.NoticeStopped {
			out = append(out, n.Spent.USD)
		}
	}
	return out
}

// recorded is a stored run of DEMO-1.
func recorded(role model.Role) model.Run {
	return model.Run{RunID: bson.NewObjectID(), Role: role, TaskKey: "DEMO-1", At: utc.Now()}
}

func TestOrchestrator_OffPausedAndLive(t *testing.T) {
	w := newWorld(t)
	changed := 0
	w.cfg.Changed = func(context.Context, string, bson.ObjectID) { changed++ }
	w.build()
	assert.Equal(t, orchestrator.StatusOff, w.status())
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrOff)
	require.ErrorIs(t, w.svc.SetPaused(w.ctx, w.project, true), orchestrator.ErrOff)

	w.on()
	assert.Equal(t, orchestrator.StatusWaiting, w.status())
	require.NoError(t, w.may(model.RoleOrchestrator))

	require.NoError(t, w.svc.SetPaused(w.ctx, w.project, true))
	assert.True(t, w.wrote.pauses[0].paused)
	w.set.Paused = true
	assert.Equal(t, orchestrator.StatusPaused, w.status())
	for _, role := range []model.Role{model.RoleOrchestrator, model.RoleExecutor, model.RoleReview} {
		require.ErrorIs(t, w.may(role), orchestrator.ErrPaused, role)
	}
	w.save(worldInput())
	assert.False(t, w.saved().how.Paused, "saving the settings does not end a pause")
	require.NoError(t, w.svc.SetPaused(w.ctx, w.project, false))
	assert.False(t, w.wrote.pauses[1].paused)
	w.set.Paused = false
	require.NoError(t, w.may(model.RoleExecutor))

	own := recorded(model.RoleOrchestrator)
	require.NoError(t, w.svc.Started(w.ctx, &own))
	assert.Equal(t, own.RunID, w.wrote.added[0].RunID)
	w.runsOf(1, own)
	w.live = &orchestrator.LiveRun{OwnerID: "alice", Tick: &runnermodel.Tick{ID: own.RunID, At: w.now()}}
	assert.Equal(t, orchestrator.StatusRunning, w.status())
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrRunning)
	live, over := recorded(model.RoleExecutor), recorded(model.RoleExecutor)
	w.runsOf(2, own, live, over)
	require.NoError(t, w.may(model.RoleExecutor))
	w.runsOf(3, own, live, recorded(model.RoleReview))
	require.ErrorIs(t, w.may(model.RoleExecutor), orchestrator.ErrExecutors)
	assert.Positive(t, changed)
}

// At the limit no run starts, whatever its role, and the owner is told once.
func TestOrchestrator_SpendLimit(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.spends(4, 0)
	require.NoError(t, w.may(model.RoleOrchestrator))
	assert.Equal(t, []model.Notice{model.NoticeNear}, w.wrote.told)
	w.set.WarnedDay = model.NoticeDay(w.now()) // as stored
	w.spends(4, 1)

	w.sendErr = errors.New("no temporal")
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrLimit)
	assert.Empty(t, w.told())
	assert.Len(t, w.wrote.told, 1, "a notice that was not sent is not marked")
	w.sendErr = nil
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrLimit)
	assert.Equal(t, []model.Notice{model.NoticeNear, model.NoticeStopped}, w.wrote.told)
	w.set.ToldDay = model.NoticeDay(w.now()) // as stored
	for _, role := range []model.Role{model.RoleExecutor, model.RoleReview, model.RoleOrchestrator} {
		require.ErrorIs(t, w.may(role), orchestrator.ErrLimit, role)
	}
	assert.Equal(t, []float64{5}, w.told(), "a notice that failed is sent at the next event, then never again")
	assert.Equal(t, orchestrator.StatusLimit, w.status())

	w.save(worldInput())
	assert.Empty(t, w.saved().how.TellAgain, "the same limit: not told again")
	in := worldInput()
	in.DailyUSD = 6
	w.save(in)
	assert.Contains(t, w.saved().how.TellAgain, model.NoticeStopped, "the new limit is another one")
	w.set.DailyUSD, w.set.ToldDay = 6, ""
	require.NoError(t, w.may(model.RoleExecutor))
	w.spends(5, 1)
	require.ErrorIs(t, w.may(model.RoleExecutor), orchestrator.ErrLimit)
	assert.Equal(t, []float64{5, 6}, w.told())
}

// A token, a run token or a job never changes the settings.
func TestOrchestrator_OnlyTheOwnerChanges(t *testing.T) {
	w := newWorld(t)
	w.on()
	plain := tenant.Set(context.Background(), "alice")
	for name, ctx := range map[string]context.Context{
		"no session":              plain,
		"token":                   actor.Set(plain, actor.Actor{ID: "tok", Type: actor.TypeAgent}),
		"token with the web mark": project.WithOwnerSession(actor.Set(plain, actor.Actor{ID: "tok", Type: actor.TypeAgent})),
	} {
		in := worldInput()
		in.DailyUSD = 500
		require.ErrorIs(t, w.svc.Save(ctx, w.project, in), orchestrator.ErrOwnerOnly, name)
		require.ErrorIs(t, w.svc.SetPaused(ctx, w.project, true), orchestrator.ErrOwnerOnly, name)
	}
	assert.Empty(t, w.wrote.saves)
	assert.Empty(t, w.wrote.pauses)
}
