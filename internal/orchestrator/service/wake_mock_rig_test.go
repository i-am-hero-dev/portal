package service_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/pkg/utc"
)

// later is enough for an event to be read, and for the wait for more of them.
const later = 65 * time.Second

// untilNoon has the tests that move the clock on start at noon of the next day: near
// midnight a few steps would reach another day, with a budget and a log of its own.
func untilNoon() time.Duration { return noon().AddDate(0, 0, 1).Sub(utc.Now()) }

// wakeSettle is how old an event is when a run has read it.
const wakeSettle = 2 * time.Second

// justOn states the settings that turning it on stores.
func (w *world) justOn() {
	w.on()
	w.set.WokenAt, w.set.WokenBy = w.now(), model.EventOn
}

// newWakes is a project whose first run, for turning it on, is over.
func newWakes(t *testing.T) *ticker {
	w := newWorld(t)
	s := &ticker{world: w, runners: w.runners()}
	w.save(worldInput())
	assert.True(t, w.saved().set.On)
	assert.Equal(t, model.EventOn, w.saved().set.WokenBy)
	w.justOn()
	w.skip = untilNoon()
	w.wake()
	assert.Contains(t, s.woke(), "turned you on")
	s.end(true)
	w.skip += later
	require.False(t, w.wake().Over)
	require.Len(t, s.texts, 1, "nothing happened")
	return s
}

// woke returns what woke the orchestrator last.
func (s *ticker) woke() string { return s.runners.why(s.world) }

// newest is the run that Store.AddRun got last.
func (s *ticker) newest() *model.Run {
	require.NotEmpty(s.world.t, s.wrote.added)
	return &s.wrote.added[len(s.wrote.added)-1]
}

// end ends the newest run; done: it finished its turn. From then on Store.OwnRuns also
// reads a run of this moment, and after a finished one Events.Between reads nothing old.
func (s *ticker) end(done bool) {
	of, ours, err := s.svc.RunEnded(s.ctx, s.newest().RunID)
	require.NoError(s.world.t, err)
	require.True(s.world.t, ours)
	require.Equal(s.world.t, s.project, of)
	past := model.Run{ProjectID: s.project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: s.now(), Through: s.now().Add(-wakeSettle)}
	s.read.own = append([]model.Run{past}, s.read.own...)
	if done {
		s.handled, s.events = append(s.handled, past.RunID), nil
	}
}

// toldOf states that Events.Told also reads a finished run of this moment, told of these.
func (s *ticker) toldOf(woke ...model.Reason) {
	s.earlier = append(s.earlier, model.Run{Through: s.now(), Log: &model.Log{Woke: woke}})
}

// finishTold checks what the log of the newest run was stored with, ends the run, and
// states that Events.Told reads it.
func (s *ticker) finishTold(woke ...model.Reason) {
	stored := slices.Clone(s.newest().Log.Woke)
	for i := range stored {
		stored[i].Asks = false // the store does not keep it
	}
	for _, r := range woke {
		require.Contains(s.world.t, stored, r)
	}
	s.end(true)
	s.toldOf(woke...)
}

// readsAfterTheTold checks that the last look read only what no finished run had read.
func (s *ticker) readsAfterTheTold() {
	require.NotEmpty(s.world.t, s.read.own)
	assert.Equal(s.world.t, s.read.own[0].Through, s.betweenFor.Since)
}

func about(kind model.EventKind, key string) model.Reason {
	return model.Reason{Kind: kind, TaskKey: key}
}

// happen states that Events.Between reads these too; one without a time happens now.
func (s *ticker) happen(events ...model.Event) {
	for i := range events {
		if events[i].At.IsZero() {
			events[i].At = s.now()
		}
		s.events = append(s.events, events[i])
	}
}

// next lets what happened be read and looks.
func (s *ticker) next() service.Next {
	s.skip += later
	return s.wake()
}

// beat lets a heartbeat of an hour pass and looks.
func (s *ticker) beat() service.Next {
	s.skip += 62 * time.Minute
	return s.wake()
}
