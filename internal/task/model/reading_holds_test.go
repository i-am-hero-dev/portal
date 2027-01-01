package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReading_Holds(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, c := range map[string]struct {
		r           *Reading
		holds, next bool // next: the reading after it still knows of a back
	}{
		"none":                         {nil, false, false},
		"runs":                         {&Reading{ExpiresAt: now.Add(time.Second)}, true, false},
		"its time is over":             {&Reading{ExpiresAt: now}, false, false},
		"could not start":              {&Reading{ExpiresAt: now, Ended: "x", NoReader: true}, false, false},
		"ready":                        {&Reading{Outcome: ReadingReady}, false, false},
		"ready after a back":           {&Reading{Outcome: ReadingReady, SentBack: true}, false, false},
		"back":                         {&Reading{Outcome: ReadingBack, SentBack: true}, true, true},
		"back, stored before a mark":   {&Reading{Outcome: ReadingBack}, true, true},
		"could not start after a back": {&Reading{ExpiresAt: now, NoReader: true, SentBack: true}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.holds, c.r.Holds(now))
			n := &Reading{}
			c.r.Next(n)
			assert.Equal(t, c.next, n.SentBack)
		})
	}
}
