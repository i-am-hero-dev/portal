package service_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// gets is what the saved settings have the session for.
func (w *world) gets(id string) string {
	s := w.saved().set
	return s.Use(id)
}

func TestPickUp_WhoGetsWhat(t *testing.T) {
	for name, c := range map[string]struct {
		id     string
		hosted bool
		use    string
	}{
		"Claude":                             {"new", true, model.UseTasks},
		"Codex, nobody else reviews":         {"codex-new", false, model.UseReviews},
		"Codex, a computer hosts reviewers":  {"codex-new", true, ""},
		"another program is for the owner's": {"pi-new", false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.cfg.Hosted = func(context.Context) (bool, error) { return c.hosted, nil }
			w.build()
			w.on()
			require.NoError(t, w.svc.PickUp(w.ctx, w.project, c.id))
			if c.use == "" {
				assert.Empty(t, w.wrote.saves)
				return
			}
			assert.Equal(t, c.use, w.gets(c.id))
			assert.Equal(t, model.UseTasks, w.gets("s1"), "the others stay")
		})
	}
}

func TestPickUp_NeverAProjectManager(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.open = append(w.open, orchestrator.Session{ID: "new", NoWork: true, NoReview: true})
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
	assert.Empty(t, w.wrote.saves)
}

// While what its key allows is not known, nothing is stored and the pickup stays open.
func TestPickUp_WaitsForTheKey(t *testing.T) {
	for name, c := range map[string]struct{ forget, know func(*world) }{
		"no row yet": {
			func(w *world) { w.unknown = []string{"new"} },
			func(w *world) { w.unknown = nil },
		},
		"the key is not recorded": {
			func(w *world) { w.open = append(w.open, orchestrator.Session{ID: "new", KeyUnknown: true}) },
			func(w *world) { w.open[len(w.open)-1].KeyUnknown = false },
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.on()
			c.forget(w)
			require.Error(t, w.svc.PickUp(w.ctx, w.project, "new"))
			assert.Empty(t, w.wrote.saves)
			c.know(w)
			require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
			assert.Equal(t, model.UseTasks, w.gets("new"))
		})
	}
}

func TestPickUp_OffPausedAndNotTheOwner(t *testing.T) {
	w := newWorld(t)
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
	assert.Empty(t, w.wrote.saves, "it was never on")
	w.on()
	bob := actor.WithOwner(tenant.Set(context.Background(), "alice"), "bob")
	require.NoError(t, w.svc.PickUp(bob, w.project, "new"))
	assert.Empty(t, w.wrote.saves, "a session of another member")
	w.set.Paused = true
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
	assert.Equal(t, model.UseTasks, w.gets("new"))
	assert.False(t, w.saved().how.Paused, "the pause stays")
}

// Sessions that ended make room for new ones. When all are open, none is dropped.
func TestPickUp_AFullList(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.set.Sessions, w.open = nil, nil
	for i := range model.MaxSessions {
		id := fmt.Sprintf("s%d", i)
		w.set.Sessions, w.open = append(w.set.Sessions, id), append(w.open, orchestrator.Session{ID: id})
	}
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
	assert.Empty(t, w.wrote.saves)

	w.open = w.open[1:]
	w.open[0].GoneSince = w.now().Add(-8 * 24 * time.Hour)
	w.open[1].GoneSince = w.now().Add(-2 * 24 * time.Hour) // it may be back
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
	got := w.saved()
	assert.Equal(t, append(slices.Clone(w.set.Sessions[2:]), "new"), got.set.Sessions)
	assert.Contains(t, got.how.Change.What, "ended sessions taken off the list: 2")
}

// The owner opens a session in the project's folder: it gets tasks by itself, the log
// names iamhero, and the next run may hand tasks to it.
func TestPickUp_ANewSessionGetsTasks(t *testing.T) {
	w := newWorld(t)
	r := w.runners()
	w.on()
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "new"))
	assert.Equal(t, model.UseTasks, w.gets("new"))
	last := w.saved().how.Change
	assert.Equal(t, []string{"new session picked up: gets tasks (new)"}, last.What)
	assert.Equal(t, "iamhero", last.By)

	w.set.Sessions = []string{"s1", "new"} // as stored
	w.open = append(w.open, orchestrator.Session{ID: "new"})
	_, err := w.svc.StartOwn(w.ctx, w.project, "session new is free")
	require.NoError(t, err)
	assert.Contains(t, r.started[0].Prompt, "s1, new", "it may hand tasks to it")

	// The owner's choice stays.
	w.save(worldInput())
	assert.Empty(t, w.gets("new"))
}
