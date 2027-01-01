package sessionrelay

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// openThreads is what the link lists now.
func openThreads(r *Relay) []CodexThread {
	ts, _ := r.Codex.openThreads(context.Background(), r, utc.Now())
	return ts
}

// A session of a few days has more history than one frame may hold. The
// resume does not ask for it, so its messages are delivered.
func TestCodex_LongHistoryIsDelivered(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.history = codexReadLimit + 1
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "review it"}})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Delivered}}, hub.settled)
	require.NoError(t, r.Codex.probe(context.Background(), "t1"))
}

// An answer that breaks the connection names the reason, not only silence.
func TestCodexCall_SaysWhyTheConnectionEnded(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.history = codexReadLimit + 1
	c, err := dialCodex(context.Background(), sock)
	require.NoError(t, err)
	defer c.Close()
	err = c.Call(context.Background(), "thread/resume", map[string]any{keyThreadID: "t1"}, nil)
	require.ErrorIs(t, err, errNoAnswer)
	assert.Contains(t, err.Error(), "too big")
}

// The daemon lists the thread but does not hold it: the session is open in
// its terminal, so it never ends; the hub gets the reason instead.
func TestCodex_StuckThreadStaysOpenWithItsReason(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.refuse["thread/resume"] = true
	hub := newFakeHub(t, nil)
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	for range unresumableAfter {
		r.Codex.backoff.failed("codex-t1", utc.Now(), r.Codex.probe(context.Background(), "t1"))
	}
	hub.asked = nil
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"codex-t1 Stop", "codex-t1 Stop"}, hub.events, "announced again at once, never ended")
	assert.Empty(t, hub.problems[0])
	assert.Contains(t, hub.problems[1], "thread not found")
	assert.Empty(t, hub.asked, "its messages are not leased")
}

func TestHomeless(t *testing.T) {
	t.Setenv("HOME", "/home/alice")
	assert.Equal(t, "dial ~/.codex/x.sock: refused", homeless("dial /home/alice/.codex/x.sock: refused"))
}
