package sessionrelay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// A listed thread the daemon cannot resume is not leased again on the next
// poll: its message waits for the pause instead of looping.
func TestCodex_UnresumableThreadIsPaused(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle", "t2": "idle"})
	fc.refuse["thread/resume"] = true
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "x"}})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Failed}}, hub.settled)

	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"codex-t2"}, hub.asked, "the failed thread waits out its pause")
}

// The pause doubles up to five minutes; after five failures in a row the
// thread is stuck: it has a reason and is not leased even when its pause is
// over. One successful resume clears it.
func TestResumeBackoff_GrowsThenStuckThenClears(t *testing.T) {
	var b resumeBackoff
	now := utc.Now()
	ts := []CodexThread{{SessionID: "codex-a"}, {SessionID: "codex-b"}}
	refused := errors.New("thread not found")
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second}
	for i, p := range want {
		assert.Empty(t, b.problem("codex-a"), "not stuck before failure %d", i+1)
		assert.Equal(t, p, b.failed("codex-a", now, refused), "failure %d", i+1)
	}
	assert.Contains(t, b.problem("codex-a"), "thread not found")
	assert.Empty(t, b.problem("codex-b"))
	for range 5 {
		b.failed("codex-a", now, refused)
	}
	assert.Equal(t, resumeMaxPause, b.failed("codex-a", now, refused))

	assert.Equal(t, []CodexThread{{SessionID: "codex-b"}}, b.leasable(ts, now))
	assert.Equal(t, []CodexThread{{SessionID: "codex-b"}}, b.leasable(ts, now.Add(resumeMaxPause)), "stuck: only a probe brings it back")

	b.resumed("codex-a")
	assert.Empty(t, b.problem("codex-a"))
	assert.Len(t, b.leasable(ts, now), 2)
}

// Several messages for one thread in the same lease cost one resume: the
// rest wait out the pause the first failure started.
func TestCodex_OneResumePerBatch(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.refuse["thread/resume"] = true
	hub := newFakeHub(t, []Leased{
		{ID: "m1", SessionID: "codex-t1", Text: "a"},
		{ID: "m2", SessionID: "codex-t1", Text: "b"},
		{ID: "m3", SessionID: "codex-t1", Text: "c"},
	})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Failed}, {"m2", Failed}, {"m3", Failed}}, hub.settled)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	n := 0
	for _, c := range fc.calls {
		if c == "thread/resume t1" {
			n++
		}
	}
	assert.Equal(t, 1, n, "one resume for the whole batch")
}

// A stuck thread is probed in the background once its pause is over; when it
// answers its problem is gone, with no message needed to bring it back. A thread that still fails starts its next pause.
func TestCodex_StuckThreadComesBack(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	hub := newFakeHub(t, nil)
	r := codexRelay(t, hub, sock, true)
	r.Codex.backoff.state = map[string]resumeFails{"codex-t1": {count: unresumableAfter, until: utc.Now().Add(-time.Second)}}
	require.NoError(t, r.Once(context.Background()))
	require.Eventually(t, func() bool { return !r.Codex.probing.Load() }, 8*time.Second, 10*time.Millisecond)
	assert.False(t, r.Codex.backoff.paused("codex-t1", utc.Now()), "probed and answered")
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"codex-t1 Stop", "codex-t1 Stop"}, hub.events, "told at once that it takes messages again")
	assert.NotEmpty(t, hub.problems[0])
	assert.Empty(t, hub.problems[1])

	fc.mu.Lock()
	fc.refuse["thread/resume"] = true
	fc.mu.Unlock()
	r.Codex.backoff.state = map[string]resumeFails{"codex-t1": {count: unresumableAfter, until: utc.Now().Add(-time.Second)}}
	require.NoError(t, r.Once(context.Background()))
	require.Eventually(t, func() bool { return r.Codex.backoff.paused("codex-t1", utc.Now()) }, 8*time.Second, 10*time.Millisecond, "still not open: next pause")
}

// A probe round runs beside the poll: a stuck thread the daemon hangs on
// does not hold back the lease for the healthy ones.
func TestCodex_ProbeDoesNotBlockThePoll(t *testing.T) {
	_, sock := newFakeCodex(t, map[string]string{"t1": "idle", "t2": "idle"})
	hub := newFakeHub(t, nil)
	r := codexRelay(t, hub, sock, true)
	r.Codex.backoff.state = map[string]resumeFails{"codex-t1": {count: unresumableAfter, until: utc.Now().Add(-time.Second)}}
	r.Codex.probing.Store(true) // a round is already running (hung)
	start := utc.Now()
	require.NoError(t, r.Once(context.Background()))
	assert.Less(t, utc.Now().Sub(start), 8*time.Second)
	assert.Equal(t, []string{"codex-t2"}, hub.asked, "only the healthy thread is leased; the stuck one waits for its probe")
}
