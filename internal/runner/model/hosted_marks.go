package model

import (
	"time"

	"github.com/i-am-hero-dev/agents/agent"

	event "iamhero.dev/internal/agentevent/model"
)

// HostedMark counts the tool calls and turns of one slot of the activity strip.
type HostedMark struct {
	At time.Time `bson:"at"`
	N  int       `bson:"n"`
}

// mark keeps the event for the activity strip. The events themselves expire and
// are too many to count for a page.
func (s *HostedState) mark(kind string, received time.Time) {
	if kind != string(agent.EventToolUse) && kind != string(agent.EventAccepted) {
		return
	}
	at := received.UTC().Truncate(event.ActivitySlot)
	if n := len(s.Marks); n > 0 && !s.Marks[n-1].At.Before(at) {
		s.Marks[n-1].N++
		return
	}
	s.Marks = append(s.Marks, HostedMark{At: at, N: 1})
	if over := len(s.Marks) - event.ActivitySlots; over > 0 {
		s.Marks = s.Marks[over:]
	}
}

// Activity is the strip of a hosted run up to now.
func (r *Run) Activity(now time.Time) event.ActivityStrip {
	var strip event.ActivityStrip
	start := event.ActivityStart(now)
	for _, m := range r.Hosted.Marks {
		strip.Add(m.At, start, m.N)
	}
	return strip
}
