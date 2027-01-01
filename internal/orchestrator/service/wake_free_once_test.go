package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// It is told once, so the first message names it however much else happened.
func TestWake_AFreeSessionBeforeManyEvents(t *testing.T) {
	s := newWakes(t)
	s.happen(model.Event{Kind: model.EventIdle, SessionID: "s1"})
	s.skip += time.Second
	for i := range 80 {
		s.handOver(fmt.Sprintf("DEMO-%d", 100+i))
	}
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "older events are not listed")
	assert.Contains(t, s.woke(), "session s1 is free")
	assert.Contains(t, s.newest().Log.Woke, model.Reason{Kind: model.EventIdle, Who: "s1"}, "the log of the run names it too")
}
