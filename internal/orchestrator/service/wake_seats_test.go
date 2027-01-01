package service_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
)

// All sessions work when a task can be started: the run is told to queue them in
// their order, and not when a session is free or asks for work.
func TestWake_NobodyIsFreeForAReadyTask(t *testing.T) {
	const (
		full  = "no session for tasks is free"
		order = "down to the last of the goal or that holds main"
	)
	s := newWakes(t)
	ready := func(key string) model.Event { return model.Event{Kind: model.EventReady, TaskKey: key, Unheld: true} }
	asks := model.Event{Kind: model.EventAsks, SessionID: "s1", Slots: 1}
	run := func(events ...model.Event) string {
		s.happen(events...)
		s.next()
		why := s.woke()
		s.end(true)
		return why
	}
	why := run(ready("DEMO-41"))
	assert.Contains(t, why, "DEMO-41 can be started now")
	assert.Contains(t, why, full)
	assert.Contains(t, why, order)

	why = run(asks, ready("DEMO-42"))
	assert.Contains(t, why, "DEMO-42 can be started now")
	assert.NotContains(t, why, full)

	five := []model.Event{asks}
	for i := range 5 {
		five = append(five, ready(fmt.Sprintf("DEMO-5%d", i)))
	}
	why = run(five...)
	assert.Contains(t, why, "session s1 asks for work (1)")
	assert.Contains(t, why, full, "one of five has a session")
	assert.Contains(t, why, order)

	s.free = []string{"s1"}
	why = run(ready("DEMO-43"))
	assert.Contains(t, why, "DEMO-43 can be started now")
	assert.NotContains(t, why, full)
}
