//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// freed returns the events that say DEMO-81 can be started, for a look that reads until a moment.
func (r *handRig) freed(until time.Time) []model.Event {
	r.t.Helper()
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Sessions: []string{"author"}, Since: until.Add(-time.Minute), Until: until})
	require.NoError(r.t, err)
	var out []model.Event
	for _, e := range events {
		if e.Kind == model.EventReady && e.TaskKey == "DEMO-81" {
			out = append(out, e)
		}
	}
	return out
}

// toldOf stores a run that told of the free back.
func (r *handRig) toldOf(e model.Event, done bool) {
	log := model.NewLog(nil)
	log.Told = []model.Told{{TaskKey: e.TaskKey, After: e.FreeAfter}}
	r.ran(model.RoleOrchestrator, r.now, done, log)
}

// A free back is an event at every look until a run that finished was told of it; a
// run that was lost takes nothing away.
func TestBetween_AFreeBackIsToldOnce(t *testing.T) {
	r := newHand(t)
	r.back("DEMO-81", "")
	got := r.freed(r.now)
	require.Len(t, got, 1)
	assert.True(t, got[0].Unheld)
	assert.False(t, got[0].FreeAfter.IsZero())

	r.toldOf(got[0], false)
	require.Len(t, r.freed(r.now.Add(time.Hour)), 1, "that run was lost")
	r.toldOf(got[0], true)
	assert.Empty(t, r.freed(r.now.Add(2*time.Hour)))
}

// Its date comes, or its last dependency is closed: it is told then, once; not while its
// author has it.
func TestBetween_ABackThatCanBeStarted(t *testing.T) {
	for name, byDate := range map[string]bool{"its date comes": true, "its last dependency is closed": false} {
		for _, assigned := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				r := newHand(t)
				k, _ := r.back("DEMO-81", "author")
				dep := r.put("DEMO-90", taskmodel.StatusInProgress, "", nil)
				waits := bson.M{"status": taskmodel.StatusTodo, "dependsOn": []bson.ObjectID{dep.ID}}
				if byDate {
					waits = bson.M{"status": taskmodel.StatusTodo, "deferUntil": r.now.Add(3 * time.Minute)}
				}
				r.change(k, waits)
				assert.Empty(t, r.freed(r.now.Add(time.Minute)), "it waits")
				if !byDate {
					r.change(dep, bson.M{"status": taskmodel.StatusDone, "statusHistory": bson.A{taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusDone, ChangedBy: "bob", ChangedAt: r.now.Add(3 * time.Minute)}}})
				}
				if assigned {
					r.change(k, bson.M{"assignment": r.given("author", r.now.Add(time.Hour))})
					assert.Empty(t, r.freed(r.now.Add(3*time.Minute+30*time.Second)), "its author has it")
					return
				}
				got := r.freed(r.now.Add(3*time.Minute + 30*time.Second))
				require.Len(t, got, 1)
				r.toldOf(got[0], true)
				assert.Empty(t, r.freed(r.now.Add(30*time.Minute)))
			})
		}
	}
}
