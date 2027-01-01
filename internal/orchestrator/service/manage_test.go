package service_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// managing is the context of a key of alice.
func managing() context.Context {
	return actor.WithOwner(actor.Set(tenant.Set(context.Background(), "alice"), actor.Actor{ID: "tok#1", Type: actor.TypeAgent, Name: "manager · key 3f9a1c"}), "alice")
}

func (w *world) manage(p orchestrator.Patch) []string {
	what, err := w.svc.Manage(managing(), w.project, &p)
	require.NoError(w.t, err)
	return what
}

func TestManage_ChangesOnlyWhatIsNamed(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.set.OnAt = w.now().Add(-time.Hour)
	what := w.manage(orchestrator.Patch{Executors: new(4), Session: "s9", Uses: []orchestrator.SessionUse{{ID: "s1", Use: model.UseReviews}, {ID: "s2", Use: model.UseTasks}}})
	assert.Equal(t, []string{"live executors 2 → 4", "session s1: tasks → reviews", "session s2: not used → tasks"}, what)

	got := w.saved()
	set := got.set
	assert.Equal(t, 4, set.Executors)
	assert.Equal(t, []string{"s2"}, set.Sessions)
	assert.Equal(t, []string{"s1"}, set.Reviewers)
	assert.True(t, set.On)
	assert.Equal(t, "DEMO-1", set.Goal)
	assert.Equal(t, "alice", set.OwnerID)
	assert.InDelta(t, 5, set.DailyUSD, 1e-9)
	assert.Equal(t, w.set.OnAt, set.OnAt, "it was not switched on again")
	assert.True(t, set.WokenAt.IsZero(), "no new step of the owner")

	last := got.how.Change
	require.NotNil(t, last)
	assert.Equal(t, "manager · key 3f9a1c", last.By)
	assert.Equal(t, "tok#1", last.ByID)
	assert.Equal(t, "s9", last.Session)
	assert.Equal(t, what, last.What)

	w.set.Executors = 4
	assert.Empty(t, w.manage(orchestrator.Patch{Executors: new(4)}))
	assert.Len(t, w.wrote.saves, 1, "nothing changed, nothing is logged")
}

func TestManage_TheDailyLimitOnlyGoesDown(t *testing.T) {
	w := newWorld(t)
	_, err := w.svc.Manage(managing(), w.project, &orchestrator.Patch{DailyUSD: new(1.0)})
	require.ErrorIs(t, err, orchestrator.ErrRaise, "there is no limit yet")
	w.on()
	for _, v := range []float64{5.01, math.Inf(1)} {
		_, err = w.svc.Manage(managing(), w.project, &orchestrator.Patch{DailyUSD: &v, Executors: new(9)})
		require.ErrorIs(t, err, orchestrator.ErrRaise)
	}
	_, err = w.svc.Manage(managing(), w.project, &orchestrator.Patch{DailyUSD: new(math.NaN())})
	require.Error(t, err)
	assert.Empty(t, w.wrote.saves, "nothing of a refused change is saved")
	assert.Equal(t, []string{"daily limit 5 → 2.5 USD"}, w.manage(orchestrator.Patch{DailyUSD: new(2.5)}))
	w.set.DailyUSD = 2.5
	_, err = w.svc.Manage(managing(), w.project, &orchestrator.Patch{DailyUSD: new(5.0)})
	require.ErrorIs(t, err, orchestrator.ErrRaise, "not even back to what it was")
}

// A save that the store refuses, as somebody saved meanwhile, is not tried again:
// what was read is old.
func TestManage_NeverWritesOverANewerSave(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.saveErr = orchestrator.ErrChanged
	_, err := w.svc.Manage(managing(), w.project, &orchestrator.Patch{Executors: new(7)})
	require.ErrorIs(t, err, orchestrator.ErrChanged)
	assert.Len(t, w.wrote.saves, 1)
}

// A pause is tried again over a change made meanwhile, and gives up in the end.
func TestSetPaused_AmongOtherChanges(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.pauseErrs = []error{orchestrator.ErrChanged, orchestrator.ErrChanged}
	require.NoError(t, w.svc.SetPaused(w.ctx, w.project, true))
	require.Len(t, w.wrote.pauses, 3)
	assert.True(t, w.wrote.pauses[2].paused)
	w.set.Paused = true
	for range 5 {
		w.pauseErrs = append(w.pauseErrs, orchestrator.ErrChanged)
	}
	require.ErrorIs(t, w.svc.SetPaused(w.ctx, w.project, false), orchestrator.ErrChanged)
	assert.Empty(t, w.pauseErrs)
}

// A form that was open while a key lowered the limit does not bring it back.
func TestSave_AFormFromBeforeAChange(t *testing.T) {
	w := newWorld(t)
	w.on()
	in := worldInput()
	in.Version = new(w.set.Version)
	w.set.Version, w.set.DailyUSD = w.set.Version+1, 2 // as stored after the key
	require.ErrorIs(t, w.svc.Save(w.ctx, w.project, in), orchestrator.ErrChanged)
	assert.Empty(t, w.wrote.saves)
	in.Version = new(w.set.Version)
	require.NoError(t, w.svc.Save(w.ctx, w.project, in))
}

func TestManage_PauseAndResume(t *testing.T) {
	w := newWorld(t)
	_, err := w.svc.Manage(managing(), w.project, &orchestrator.Patch{Paused: new(true)})
	require.ErrorIs(t, err, orchestrator.ErrOff)
	w.on()
	assert.Equal(t, []string{"paused"}, w.manage(orchestrator.Patch{Paused: new(true)}))
	assert.True(t, w.saved().set.Paused)
	assert.True(t, w.saved().how.Paused)
	w.set.Paused = true
	assert.Equal(t, orchestrator.StatusPaused, w.status())
	w.manage(orchestrator.Patch{Heartbeat: new(30)})
	assert.True(t, w.saved().set.Paused, "another change does not end the pause")
	assert.Equal(t, []string{"resumed"}, w.manage(orchestrator.Patch{Paused: new(false)}))
	assert.False(t, w.saved().set.Paused)
	assert.True(t, w.saved().how.Paused)
	assert.Equal(t, model.EventResumed, w.saved().set.WokenBy)
}

func TestManage_Refused(t *testing.T) {
	w := newWorld(t)
	w.on()
	for want, p := range map[string]orchestrator.Patch{
		"live executors": {Executors: new(11)},
		"heartbeat":      {Heartbeat: new(0)},
		"no task DEMO-9": {Goal: new("DEMO-9")},
		"not open":       {Uses: []orchestrator.SessionUse{{ID: "gone", Use: model.UseTasks}}},
		"once":           {Uses: []orchestrator.SessionUse{{ID: "s1", Use: ""}, {ID: "s1", Use: model.UseTasks}}},
		"is for tasks":   {Uses: []orchestrator.SessionUse{{ID: "s1", Use: "lunch"}}},
	} {
		_, err := w.svc.Manage(managing(), w.project, &p)
		require.ErrorContains(t, err, want)
	}
	assert.Empty(t, w.wrote.saves)
}

// The site logs its own changes too, and a pause only when it is one.
func TestChanges_OfTheSite(t *testing.T) {
	w := newWorld(t)
	w.on()
	require.NoError(t, w.svc.SetPaused(w.ctx, w.project, true))
	w.set.Paused = true
	require.NoError(t, w.svc.SetPaused(w.ctx, w.project, true))
	require.Len(t, w.wrote.pauses, 1, "an open form stays good when nothing changed")
	require.NoError(t, w.svc.SetPaused(w.ctx, w.project, false))
	require.Len(t, w.wrote.pauses, 2)
	require.NotNil(t, w.wrote.pauses[0].change)
	assert.Equal(t, []string{"paused"}, w.wrote.pauses[0].change.What)
	require.NotNil(t, w.wrote.pauses[1].change)
	assert.Equal(t, "alice", w.wrote.pauses[1].change.ByID)
}
