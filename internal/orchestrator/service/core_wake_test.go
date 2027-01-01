package service_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	"iamhero.dev/pkg/utc"
)

func TestWake_AnEventStartsOneRun(t *testing.T) {
	s := newWakes(t)
	why := coreTold(s, coreReview("DEMO-2"))
	assert.Contains(t, why, "DEMO-2 was handed over for review")
	assert.NotContains(t, why, "turned you on")
	coreLive(s)
	s.wake()
	assert.Len(t, s.texts, 2, "it is live")
	coreFinished(s)
	s.next()
	assert.Len(t, s.texts, 2, "the event was named once")
	s.readsAfterTheTold()
}

func TestWake_EventsOfALiveRunStartOneMore(t *testing.T) {
	s := newWakes(t)
	coreTold(s, coreReview("DEMO-2"))
	coreLive(s)
	var waited []model.Event
	for i := 11; i <= 15; i++ {
		e := coreReview("DEMO-" + strconv.Itoa(i))
		e.At = s.now()
		s.happen(e)
		waited = append(waited, e)
		s.next()
	}
	require.Len(t, s.texts, 2)
	coreFinished(s)
	s.happen(waited...) // what came after that run read
	s.wake()
	require.Len(t, s.texts, 3)
	for i := 11; i <= 15; i++ {
		assert.Contains(t, s.woke(), "DEMO-"+strconv.Itoa(i)+" was handed over")
	}
	assert.NotContains(t, s.woke(), "DEMO-2 ")
	s.readsAfterTheTold()
	coreLive(s)
	coreFinished(s)
	s.next()
	assert.Len(t, s.texts, 3)
	s.readsAfterTheTold()
}

func TestWake_Heartbeat(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{{Kind: model.EventNobody, TaskKey: "DEMO-2", At: s.now()}}
	s.skip += 57 * time.Minute
	next := s.wake()
	assert.Len(t, s.texts, 1, "sooner than the heartbeat")
	assert.WithinDuration(t, s.now().Add(2*time.Minute), next.At, time.Minute)
	s.skip += 3 * time.Minute
	s.wake()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "the heartbeat: no run for 60 minutes")
	s.end(true)
	s.skip += time.Minute
	s.wake()
	assert.Len(t, s.texts, 2, "the next one is an hour later")
}

// Nothing was running when the event came, and nobody told of it: the look that a nudge
// asks for names it.
func TestWake_AfterTheWaiterWasDown(t *testing.T) {
	s := newWakes(t)
	s.happen(coreReview("DEMO-2"))
	s.skip += 20 * time.Minute
	in := orchtemporal.Input{TenantID: "alice", ProjectID: s.project.Hex()}
	next, err := (&orchtemporal.Activity{Waker: s.svc}).Look(context.Background(), in)
	require.NoError(t, err)
	assert.False(t, next.Over)
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 was handed over")
}

func TestWake_NoMachineLosesNothing(t *testing.T) {
	s := newWakes(t)
	machine := coreMachine(s)
	seen, away := machine.LastSeenAt, utc.Now().Add(-time.Hour)
	machine.LastSeenAt = &away
	s.happen(coreReview("DEMO-2"))
	s.next()
	assert.Len(t, s.texts, 1, "no run waits for a machine that is away")
	const offline = "the runner on studio is offline"
	require.Equal(t, []string{offline}, s.wrote.notStarted)
	s.set.NotStarted = offline // as stored
	s.happen(coreReview("DEMO-3"))
	machine.LastSeenAt = seen
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 ")
	assert.Contains(t, s.woke(), "DEMO-3 ")
	require.Equal(t, []string{offline, ""}, s.wrote.notStarted)
	s.set.NotStarted = ""

	// The machine went away before it took the run, or in the middle of it.
	s.end(false)
	next := s.wake()
	assert.Len(t, s.texts, 2, "not at once again")
	assert.WithinDuration(t, s.now().Add(time.Minute), next.At, 10*time.Second)
	s.skip += time.Minute
	s.wake()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "DEMO-2 ")
	s.end(false)
	s.skip += 70 * time.Second
	s.wake()
	assert.Len(t, s.texts, 3, "the second wait is longer")
	s.skip += time.Minute
	s.wake()
	require.Len(t, s.texts, 4)
	s.end(true)
	s.skip += time.Minute
	s.wake()
	assert.Len(t, s.texts, 4)
	s.readsAfterTheTold()
}
