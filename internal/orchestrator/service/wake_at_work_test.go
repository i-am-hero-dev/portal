package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// A heartbeat that finds nothing stuck starts no run; what it finds is named. What stands
// still is what Stuck reads, tested in storage.
func TestWake_ABoundSessionWorksWithoutAClaim(t *testing.T) {
	s := newWakes(t)
	s.beat()
	require.Len(t, s.texts, 1)
	assert.Len(t, s.wrote.checked, 1)

	s.stuck = []model.Event{
		{Kind: model.EventNobody, TaskKey: "DEMO-2", At: s.now()},
		{Kind: model.EventStuck, TaskKey: "DEMO-2", SessionID: "silent", At: s.now()},
		{Kind: model.EventUnreviewed, TaskKey: "DEMO-3", At: s.now()},
	}
	s.beat()
	require.Len(t, s.texts, 2)
	for _, want := range []string{"DEMO-2 can be worked on and nobody does", "DEMO-2 may be stuck: session silent", "DEMO-3 is in review and nobody reviews it"} {
		assert.Contains(t, s.woke(), want)
	}
}
