package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// Two projects list the session: its room is asked of one of them, and of the next one by
// the next request.
func TestAsk_OneProjectAtATime(t *testing.T) {
	s := newAsking(t)
	other := s.other()
	s.using = []model.Settings{other, s.set}
	assert.Equal(t, "DEMO", s.ask("s1", 1).ProjectKey)
	s.stored("s1", 1)
	assert.Equal(t, "DEMO", s.ask("s1", 1).ProjectKey, "it stands")
	s.look()
	require.Contains(t, s.woke(), "session s1 asks for work (1)")
	s.end(true)

	s.skip += 11 * time.Minute
	assert.Equal(t, "SHOP", s.ask("s1", 1).ProjectKey)
	s.putWas(other.ProjectID, "s1", 1)
	s.last = &model.Ask{ProjectID: other.ProjectID, SessionID: "s1", Slots: 1, At: s.now()} // its events are not read here
	runs := len(s.texts)
	s.look()
	assert.Len(t, s.texts, runs, "the other project has it now")

	s.skip += 11 * time.Minute
	assert.Equal(t, "DEMO", s.ask("s1", 1).ProjectKey)
}

// It was off the list when a run looked, so no run was told: back on it, it asks anew.
func TestAsk_AfterItWasOffTheList(t *testing.T) {
	s := newAsking(t)
	s.ask("s1", 1)
	s.stored("s1", 1)
	s.set.Sessions = []string{"s2"}
	s.events = nil // the read leaves out what a session off the list asked
	s.handOver("DEMO-2")
	s.next()
	require.Len(t, s.texts, 2)
	require.NotContains(t, s.woke(), "session s1")
	s.end(true)

	s.set.Sessions = []string{"s1", "s2"}
	s.skip += time.Minute
	assert.False(t, s.ask("s1", 1).Earlier)
	s.stored("s1", 1)
	s.look()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "session s1 asks for work (1)")
	s.end(true)
	s.told = true
	assert.True(t, s.ask("s1", 1).Earlier, "a run was told of this one")
}

// A run was told and was lost, and then the orchestrator was off and on: nobody reads the
// events from before that any more.
func TestAsk_AfterTheRunThatWasToldIsLost(t *testing.T) {
	s := newAsking(t)
	s.ask("s1", 1)
	s.stored("s1", 1)
	s.look()
	require.Contains(t, s.woke(), "session s1 asks for work (1)")
	s.end(false)
	s.skip += time.Second
	s.set.OnAt, s.read.own = s.now(), nil // no own run since it is on again
	s.skip += time.Second
	assert.False(t, s.ask("s1", 1).Earlier)
	s.putWas(s.project, "s1", 1)
}

// The first message has no room for all events, but for each request.
func TestWake_ARequestBeforeManyEvents(t *testing.T) {
	s := newAsking(t)
	s.ask("s1", 2)
	s.stored("s1", 2)
	s.skip += time.Second
	for i := range 80 {
		s.handOver(fmt.Sprintf("DEMO-%d", 100+i))
	}
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "older events are not listed")
	assert.Contains(t, s.woke(), "session s1 asks for work (2)")
	assert.Contains(t, s.newest().Log.Woke, model.Reason{Kind: model.EventAsks, Who: "s1"}, "the log of the run names it too")
}

func TestAsk_AgainAfterARefusalIsNew(t *testing.T) {
	a := newAsking(t)
	a.ask("s1", 1)
	a.stored("s1", 1)
	a.refused = true
	assert.False(t, a.ask("s1", 1).Earlier)
}
