package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// wokenLog wakes over these events and returns the log of the run it started.
func wokenLog(t *testing.T, change func(*world), events ...model.Event) (*model.Log, string) {
	w := newWorld(t)
	r := w.runners()
	w.justOn()
	w.skip = 2 * time.Minute
	for i := range events {
		events[i].At = w.now().Add(-90 * time.Second)
	}
	w.events = events
	change(w)
	before := len(w.wrote.added)
	w.wake()
	require.Len(t, w.wrote.added, before+1)
	return w.wrote.added[before].Log, r.started[len(r.started)-1].Prompt
}

// What a wake stores is enough to name a new task and a hand-over that the run passed over.
func TestWake_ReadyAndHandedOverAskForAStep(t *testing.T) {
	ready := model.Event{Kind: model.EventReady, TaskKey: "DEMO-1", Unheld: true}
	review := model.Event{Kind: model.EventReview, TaskKey: "DEMO-2"}
	unreviewed := []model.Event{{Kind: model.EventUnreviewed, TaskKey: "DEMO-2", NoCommit: true}}

	l, _ := wokenLog(t, func(w *world) { w.free, w.stuck = []string{"s1"}, unreviewed }, ready, review)
	assert.Equal(t, []string{"DEMO-2"}, l.Asks)
	assert.Equal(t, []string{"DEMO-1"}, l.Ready)
	assert.Equal(t, []string{"s1"}, l.FreeSessions)
	assert.Equal(t, []string{"DEMO-2", "DEMO-1"}, l.MissedBy(nil, nil))

	// A review starts by itself for a commit; nobody is free for a new task.
	l, _ = wokenLog(t, func(w *world) {
		w.reviews = true
		w.stuck = append(unreviewed, model.Event{Kind: model.EventUnreviewed, TaskKey: "DEMO-3"})
	}, ready, review, model.Event{Kind: model.EventReview, TaskKey: "DEMO-3"})
	assert.Contains(t, l.Woke, model.Reason{Kind: model.EventReady, TaskKey: "DEMO-1"})
	assert.Contains(t, l.Woke, model.Reason{Kind: model.EventReview, TaskKey: "DEMO-3"})
	assert.Empty(t, l.FreeSessions)
	assert.Equal(t, []string{"DEMO-2"}, l.MissedBy(nil, nil))
}

// A verdict that sent a task back says what was done with it, and asks the run for nothing.
func TestWake_BacksThatNeedNoStep(t *testing.T) {
	l, prompt := wokenLog(t, func(*world) {},
		model.Event{Kind: model.EventBack, TaskKey: "DEMO-4", OnHold: true},
		model.Event{Kind: model.EventVerdict, TaskKey: "DEMO-5", AssignedTo: "busy"},
	)
	assert.Empty(t, l.Asks, "a run that passes over them missed nothing")
	assert.Contains(t, prompt, "and it is on hold until what it waits for is there")
	assert.Contains(t, prompt, "and it is assigned to session busy: leave it there")
}
