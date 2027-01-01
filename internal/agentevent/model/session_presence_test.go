package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/agentevent/model"
)

func TestSession_GoneSince(t *testing.T) {
	now := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	for name, c := range map[string]struct {
		s    model.Session
		gone *time.Time
	}{
		"idle, the runner sees the process":    {s: model.Session{LastEventAt: *ago(6 * time.Hour), ChannelSeenAt: ago(time.Second)}},
		"the runner is late, events are fresh": {s: model.Session{LastEventAt: *ago(time.Minute), ChannelSeenAt: ago(time.Hour)}},
		"no runner, events are fresh":          {s: model.Session{LastEventAt: *ago(14 * time.Minute)}},
		"no runner, silent for the window":     {model.Session{LastEventAt: *ago(model.ActiveWindow)}, ago(model.ActiveWindow)},
		"both silent: the newer sign":          {model.Session{LastEventAt: *ago(6 * time.Hour), ChannelSeenAt: ago(time.Hour)}, ago(time.Hour)},
		"closed":                               {model.Session{Closed: true, LastEventAt: *ago(time.Minute)}, ago(time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			var want time.Time
			if c.gone != nil {
				want = *c.gone
			}
			assert.Equal(t, want, c.s.GoneSince(now))
		})
	}
}
