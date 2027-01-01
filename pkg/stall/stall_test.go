package stall

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestWatch_CountsOnlyThePartOfAPauseInsideTheRequest(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	cpu := 5 * time.Millisecond
	w := &Watch{last: t0, cpuTime: func() time.Duration { return cpu }}
	w.wake(at(11)) // on time, give or take
	cpu = 7 * time.Millisecond
	w.wake(at(221))
	w.wake(at(231))

	for _, tc := range []struct {
		why             string
		from, to        int
		late, cpuInside time.Duration
	}{
		{"the whole pause, from the wake-up that was due", 0, 231, 200 * time.Millisecond, 2 * time.Millisecond},
		{"a request that began inside it", 100, 231, 121 * time.Millisecond, 2 * time.Millisecond},
		{"a request before it", 0, 20, 0, 0},
		{"a pause the watcher has not woken up from yet", 225, 300, 59 * time.Millisecond, 0},
	} {
		late, used := w.During(at(tc.from), at(tc.to))
		assert.Equal(t, tc.late, late, tc.why)
		assert.Equal(t, tc.cpuInside, used, tc.why)
	}
}

func TestStart_BeatsUntilStopped(t *testing.T) {
	w := Start()
	began := time.Now()
	assert.Eventually(t, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.last.After(began)
	}, 5*time.Second, beat)
	w.Stop()
	w.Stop()
}

func TestWatch_KeepsOnlyTheNewest(t *testing.T) {
	w := &Watch{last: time.Now(), cpuTime: processCPU}
	for i := range 3 * kept {
		w.wake(w.last.Add(time.Duration(50+i) * time.Millisecond))
	}
	assert.Len(t, w.pauses, kept)
}
