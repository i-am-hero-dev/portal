package service_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const stuckCanStart = "can be started now"

// stuckFreed is a back that nobody has, as the storage names it.
func stuckFreed(key string, at time.Time) model.Event {
	return model.Event{Kind: model.EventReady, TaskKey: key, Status: taskmodel.StatusInProgress, Unheld: true, FreeAfter: at, At: at}
}

// The log keeps fewer reasons than the message can name: all of these were told.
func TestWake_ManyFreeBacksAreToldOnce(t *testing.T) {
	s := newWakes(t)
	const n = model.MaxReasons + 1
	for i := range n {
		s.happen(stuckFreed(fmt.Sprintf("DEMO-%d", 100+i), s.now()))
	}
	s.next()
	require.Equal(t, n, strings.Count(s.woke(), stuckCanStart), s.woke())
	log := s.newest().Log
	assert.Len(t, log.Woke, model.MaxReasons)
	require.Len(t, log.Told, n)
	assert.Equal(t, model.Told{TaskKey: "DEMO-100", After: s.events[0].At}, log.Told[0])
}

// The message drops the oldest events when they are long: a free back among them was
// not told, so the log of the run does not say it was.
func TestWake_AFreeBackThatTheMessageHadNoRoomFor(t *testing.T) {
	s := newWakes(t)
	s.happen(stuckFreed("DEMO-81", s.now()))
	for i := range model.MaxReasons - 5 {
		s.happen(model.Event{Kind: model.EventUntaken, TaskKey: fmt.Sprintf("DEMO-%d", 100+i), SessionID: strings.Repeat("s", 128), Status: taskmodel.StatusInProgress})
	}
	s.next()
	require.Contains(t, s.woke(), "older events are not listed")
	require.NotContains(t, s.woke(), "DEMO-81")
	assert.Empty(t, s.newest().Log.Told)
}
