// Package stall notices when the process could not run its goroutines on
// time: its own work or other programs took the CPU, or the host froze. A
// single slow request cannot tell that from slow work of its own.
//
// A goroutine sleeps for a short beat over and over; waking up much later
// than asked is the sign. The CPU the process used in that time tells the
// cases apart: next to none when it was held from outside, a lot when it was
// busy itself.
package stall

import (
	"sync"
	"syscall"
	"time"
)

const (
	beat = 10 * time.Millisecond
	// slack is how late a wake-up may be before it counts. Go lets a busy
	// goroutine run 10 ms before it makes room, so less than two of those
	// turns explains nothing.
	slack = 25 * time.Millisecond
	kept  = 64 // the newest ones remembered; older requests have long ended
)

type pause struct {
	from, to time.Time
	cpu      time.Duration
}

// Watch remembers when the process ran late.
type Watch struct {
	mu      sync.Mutex
	last    time.Time     // the last wake-up
	lastCPU time.Duration // the process's CPU time at it
	cpuTime func() time.Duration
	pauses  []pause
	stop    chan struct{}
	once    sync.Once
}

// Start begins watching; Stop ends it.
func Start() *Watch {
	w := &Watch{last: time.Now(), lastCPU: processCPU(), cpuTime: processCPU, stop: make(chan struct{})}
	go func() {
		t := time.NewTimer(beat)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				w.wake(time.Now())
				t.Reset(beat)
			}
		}
	}()
	return w
}

// Stop ends the watching goroutine. Safe to call twice.
func (w *Watch) Stop() { w.once.Do(func() { close(w.stop) }) }

// processCPU is the CPU time of the whole process so far, all cores.
func processCPU() time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func (w *Watch) wake(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	cpu := w.cpuTime()
	if p, ok := w.late(now, cpu); ok {
		w.pauses = append(w.pauses, p)
		if len(w.pauses) > kept {
			w.pauses = w.pauses[1:]
		}
	}
	w.last, w.lastCPU = now, cpu
}

// late is the time between the wake-up that was due and now, if it is long.
func (w *Watch) late(now time.Time, cpu time.Duration) (pause, bool) {
	due := w.last.Add(beat)
	return pause{due, now, cpu - w.lastCPU}, now.Sub(due) > slack
}

// During is how much of the time between from and to the process ran late,
// and the CPU it used in those pauses (whole pauses, not only the part inside
// the span). One that is just ending counts too: a request can wake up and
// log before the watcher does.
func (w *Watch) During(from, to time.Time) (late, cpu time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	add := func(p pause) {
		if d := overlap(p, from, to); d > 0 {
			late += d
			cpu += p.cpu
		}
	}
	for _, p := range w.pauses {
		add(p)
	}
	if p, ok := w.late(to, w.cpuTime()); ok {
		add(p)
	}
	return late, cpu
}

func overlap(p pause, from, to time.Time) time.Duration {
	if p.from.After(from) {
		from = p.from
	}
	if p.to.Before(to) {
		to = p.to
	}
	return max(0, to.Sub(from))
}
