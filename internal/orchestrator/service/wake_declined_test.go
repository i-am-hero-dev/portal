package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
)

// Scenario S1: the run is told of a declined assignment, once.
func TestWake_ASeenAssignmentWithoutAClaimIsDeclined(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventDeclined, TaskKey: "DEMO-2", SessionID: "one", Detail: "c0ffee"})
	s.next()
	assert.Contains(t, s.woke(), "DEMO-2 can be started: session one declined it")
	assert.Contains(t, s.woke(), "Its last comment on the task is c0ffee")
	s.end(true)

	runs := len(s.texts)
	s.next()
	assert.Len(t, s.texts, runs, "told once")
	s.readsAfterTheTold()
}
