package sessionrelay

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// logLines collects what the relay logs.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// about returns the lines that name the message.
func (l *logLines) about(id string) (out []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.lines {
		if strings.Contains(s, "message "+id+" ") {
			out = append(out, s)
		}
	}
	return out
}

// Ten tries into a turn somebody else started write one line, the delivery
// after it one more, and every try is still made and settled as before.
func TestCodex_WaitingMessageIsLoggedOnce(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "active"})
	msg := Leased{ID: "m1", SessionID: "codex-t1", Text: "x", FromSession: "A"}
	hub := newFakeHub(t, []Leased{msg})
	r := codexRelay(t, hub, sock, true)
	log := &logLines{}
	r.Logf = log.logf

	for range 10 {
		hub.mu.Lock()
		hub.msgs = []Leased{msg}
		hub.mu.Unlock()
		require.NoError(t, r.Once(context.Background()))
	}
	hub.mu.Lock()
	assert.Len(t, hub.settled, 10, "each try went back to the queue")
	assert.NotContains(t, hub.settled, Result{"m1", Delivered})
	hub.msgs = []Leased{msg}
	hub.mu.Unlock()
	require.Len(t, log.about("m1"), 1)
	assert.Contains(t, log.about("m1")[0], "waits for codex-t1")
	assert.Contains(t, log.about("m1")[0], "running turn has an unknown owner")

	fc.mu.Lock()
	fc.threads["t1"] = "idle"
	fc.mu.Unlock()
	require.NoError(t, r.Once(context.Background()))
	require.Len(t, log.about("m1"), 2)
	assert.Contains(t, log.about("m1")[1], "is delivered after")
	assert.Contains(t, log.about("m1")[1], "10 tries before")
	log.mu.Lock()
	defer log.mu.Unlock()
	assert.Len(t, log.lines, 2, "no other line per try either")
}

// A message taken at the first try had no wait, so nothing is logged.
func TestCodex_MessageWithoutAWaitIsNotLogged(t *testing.T) {
	_, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	r := codexRelay(t, newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "x"}}), sock, true)
	log := &logLines{}
	r.Logf = log.logf
	require.NoError(t, r.Once(context.Background()))
	assert.Empty(t, log.about("m1"))
}

// Another reason is news, the same one again is not; each message has its own wait.
func TestCodexWaits_LogsAChangedReason(t *testing.T) {
	var w codexWaits
	log, now := &logLines{}, utc.Now()
	m1, m2 := Leased{ID: "m1", SessionID: "codex-t1"}, Leased{ID: "m2", SessionID: "codex-t1"}
	for _, reason := range []string{"busy", "busy", "refused", "refused"} {
		w.refused(log.logf, m1, reason, now)
	}
	w.refused(log.logf, m2, "refused", now)

	require.Len(t, log.about("m1"), 2)
	assert.Contains(t, log.about("m1")[0], "waits for codex-t1: busy")
	assert.Contains(t, log.about("m1")[1], "now: refused")
	assert.Len(t, log.about("m2"), 1)
}

// A message no longer handed out gets one line saying so. If it comes back after
// all, its delivery is still logged, or that it waits again.
func TestCodexWaits_AMessageThatStaysAwayMayComeBack(t *testing.T) {
	var w codexWaits
	log, now := &logLines{}, utc.Now()
	m1, m2 := Leased{ID: "m1", SessionID: "codex-t1"}, Leased{ID: "m2", SessionID: "codex-t1"}
	w.refused(log.logf, m1, "busy", now)
	w.refused(log.logf, m2, "busy", now)

	w.sweep(log.logf, now.Add(resumeMaxPause+time.Minute))
	require.Len(t, log.about("m1"), 1, "the longest pause of a thread is not yet news")
	w.sweep(log.logf, now.Add(waitQuietAfter))
	w.sweep(log.logf, now.Add(2*waitQuietAfter))
	require.Len(t, log.about("m1"), 2)
	assert.Contains(t, log.about("m1")[1], "has not been handed out to this runner for 10m0s, after 1 tries; last reason: busy")

	back := now.Add(3 * waitQuietAfter)
	w.ended(log.logf, m1, Uncertain, back)
	require.Len(t, log.about("m1"), 3)
	assert.Contains(t, log.about("m1")[2], "is uncertain after 30m0s")

	w.refused(log.logf, m2, "busy", back)
	w.refused(log.logf, m2, "busy", back)
	require.Len(t, log.about("m2"), 3)
	assert.Contains(t, log.about("m2")[2], "is handed out again and waits")

	w.sweep(log.logf, back.Add(waitForgetAfter))
	assert.Empty(t, w.state, "nothing is remembered for ever")
}

// A thread that cannot be joined is a reason to wait like any other.
func TestCodex_MessageForAnUnjoinableThreadIsLogged(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.refuse["thread/resume"] = true
	r := codexRelay(t, newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "x"}, {ID: "m2", SessionID: "codex-t1", Text: "y"}}), sock, true)
	log := &logLines{}
	r.Logf = log.logf
	require.NoError(t, r.Once(context.Background()))
	require.Len(t, log.about("m2"), 1, "held back by the pause m1 began")
	require.Len(t, log.about("m1"), 1)
	assert.Contains(t, log.about("m1")[0], "waits for codex-t1: codex thread not open")
}
