package sessionrelay

import (
	"os"
	"strings"
	"sync"
	"time"
)

// The daemon can list a thread and still not let us join it. Without a pause
// every poll leased its messages, failed the resume and put them back: a tight
// loop of log lines and hub calls. A thread whose resume failed is left out of
// the lease for a growing pause. After unresumableAfter failures in a row it is
// stuck: the hub learns the reason and refuses new messages with it. The
// session stays announced, for its terminal is open and may be working.

const (
	resumeFirstPause = 5 * time.Second
	resumeMaxPause   = 5 * time.Minute
	unresumableAfter = 5
)

// resumeBackoff remembers the threads whose resume failed. Deliveries run
// in their own goroutine while the poll reads it, hence the lock.
type resumeBackoff struct {
	mu    sync.Mutex
	state map[string]resumeFails // hub session id → failures
}

type resumeFails struct {
	count  int
	until  time.Time
	reason string // the last error
}

// failed records one failed resume, with its error, and returns the pause it starts.
func (b *resumeBackoff) failed(sessionID string, now time.Time, err error) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == nil {
		b.state = map[string]resumeFails{}
	}
	f := b.state[sessionID]
	f.count++
	pause := resumeFirstPause << (f.count - 1)
	if pause > resumeMaxPause || pause <= 0 {
		pause = resumeMaxPause
	}
	f.until, f.reason = now.Add(pause), homeless(err.Error())
	b.state[sessionID] = f
	return pause
}

// homeless takes the home folder, and with it the user's name, out of a text
// that leaves the machine.
func homeless(s string) string {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		return s
	}
	return strings.ReplaceAll(s, home, "~")
}

// resumed forgets a thread that answered again.
func (b *resumeBackoff) resumed(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.state, sessionID)
}

// problem says why a stuck thread takes no messages; "" for any other.
func (b *resumeBackoff) problem(sessionID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, bad := b.state[sessionID]
	if !bad || f.count < unresumableAfter {
		return ""
	}
	return "the Codex daemon on that machine does not open its thread (" + f.reason + "); the runner keeps trying"
}

// leasable returns the threads whose messages may be tried now. A stuck
// thread is never leased: only a successful probe (see probeStuck) brings it
// back, so a probe and a delivery cannot resume it at the same time.
func (b *resumeBackoff) leasable(ts []CodexThread, now time.Time) (lease []CodexThread) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range ts {
		f, bad := b.state[t.SessionID]
		if !bad || (f.count < unresumableAfter && !now.Before(f.until)) {
			lease = append(lease, t)
		}
	}
	return lease
}

// paused reports whether a thread is inside its pause. deliver checks it
// for every message: one lease can bring several messages for the same
// thread, and without the check they would spend the failures back to back.
func (b *resumeBackoff) paused(sessionID string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, bad := b.state[sessionID]
	return bad && now.Before(f.until)
}

// due lists the stuck threads whose pause is over. The relay probes them
// itself: a stuck thread gets no new messages (the
// hub refuses sends to it), so without a probe it would never come back.
func (b *resumeBackoff) due(ts []CodexThread, now time.Time) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, t := range ts {
		if f, bad := b.state[t.SessionID]; bad && f.count >= unresumableAfter && !now.Before(f.until) {
			out = append(out, t.SessionID)
		}
	}
	return out
}
