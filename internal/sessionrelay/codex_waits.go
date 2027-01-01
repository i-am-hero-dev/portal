package sessionrelay

import (
	"sync"
	"time"
)

// A message for a busy Codex thread goes back to the queue and is tried again
// on every poll, for as long as the turn runs. The log says when the wait
// starts, when its reason changes and how it ends, not every try.

// The runner is not told that the hub gave a message up, it only stops getting
// it. After waitQuietAfter the log says so. The message may still come back (the
// hub was away, or its thread could not be joined for long), so its wait is
// remembered until waitForgetAfter.
const (
	waitQuietAfter  = 2 * resumeMaxPause
	waitForgetAfter = 24 * time.Hour
)

// codexWaits remembers the messages that were tried and not taken. Deliveries
// run in their own goroutine, hence the lock.
type codexWaits struct {
	mu    sync.Mutex
	state map[string]codexWait // message id → its wait
}

type codexWait struct {
	session     string
	reason      string
	tries       int // refused so far
	since, last time.Time
	quiet       bool // the log said that it is no longer handed out
}

// refused records a try that did not deliver m, and logs it when the message
// starts to wait or waits for another reason than before.
func (w *codexWaits) refused(logf func(string, ...any), m Leased, reason string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.note(logf, m, reason, now)
}

// held records a message that was not tried because its thread is paused. Only
// the first time: the try that began the pause gave the exact reason.
func (w *codexWaits) held(logf func(string, ...any), m Leased, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, waiting := w.state[m.ID]; !waiting {
		w.note(logf, m, "codex thread not open", now)
	}
}

// note does the work of refused, under the lock.
func (w *codexWaits) note(logf func(string, ...any), m Leased, reason string, now time.Time) {
	now = now.Round(0) // the wall clock: the other one stands still while the machine sleeps
	if w.state == nil {
		w.state = map[string]codexWait{}
	}
	s, waiting := w.state[m.ID]
	switch {
	case !waiting:
		s.session, s.since = m.SessionID, now
		logf("session relay: message %s waits for %s: %s", m.ID, m.SessionID, reason)
	case s.quiet:
		logf("session relay: message %s is handed out again and waits for %s: %s", m.ID, m.SessionID, reason)
	case s.reason != reason:
		logf("session relay: message %s still waits for %s, now: %s", m.ID, m.SessionID, reason)
	}
	s.reason, s.last, s.quiet = reason, now, false
	s.tries++
	w.state[m.ID] = s
}

// ended closes the wait of a message that was written, with its outcome. A
// message taken at the first try had no wait and logs nothing.
func (w *codexWaits) ended(logf func(string, ...any), m Leased, outcome string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, waiting := w.state[m.ID]
	if !waiting {
		return
	}
	delete(w.state, m.ID)
	now = now.Round(0)
	logf("session relay: message %s for %s is %s after %s, %d tries before", m.ID, m.SessionID, outcome, now.Sub(s.since).Round(time.Second), s.tries)
}

// sweep logs once that a waiting message is no longer handed out, and in the end
// forgets it.
func (w *codexWaits) sweep(logf func(string, ...any), now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now = now.Round(0)
	for id, s := range w.state {
		away := now.Sub(s.last)
		if away >= waitForgetAfter {
			delete(w.state, id)
			continue
		}
		if s.quiet || away < waitQuietAfter {
			continue
		}
		s.quiet = true
		w.state[id] = s
		logf("session relay: message %s for %s has not been handed out to this runner for %s, after %d tries; last reason: %s",
			id, s.session, away.Round(time.Second), s.tries, s.reason)
	}
}
