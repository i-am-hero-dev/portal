package model

import (
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"

	event "iamhero.dev/internal/agentevent/model"
)

func TestRun_Activity(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 2, 0, 0, time.UTC)
	r := &Run{}
	seq := int64(0)
	apply := func(kind agent.EventKind, at time.Time) {
		seq++
		r.Hosted.Apply(SessionEvent{Kind: string(kind), Seq: seq}, at)
	}
	for ago := 6 * time.Hour; ago > 0; ago -= event.ActivitySlot {
		apply(agent.EventToolUse, now.Add(-ago))
	}
	assert.Len(t, r.Hosted.Marks, event.ActivitySlots, "no longer than the strip, however long the run")
	apply(agent.EventAccepted, now)
	apply(agent.EventToolUse, now.Add(time.Minute))
	apply(agent.EventText, now)
	r.Hosted.Apply(SessionEvent{Kind: string(agent.EventToolUse), Seq: 1}, now) // replayed
	strip := r.Activity(now)
	assert.Equal(t, 2, strip[event.ActivitySlots-1], "a turn and a tool call; no text and nothing twice")
	assert.Equal(t, event.ActivitySlots, strip.Busy())
	later := r.Activity(now.Add(3 * time.Hour))
	assert.Zero(t, later.Busy())
}
