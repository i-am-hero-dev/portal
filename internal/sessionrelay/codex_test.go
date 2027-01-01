package sessionrelay

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func codexRelay(t *testing.T, hub *fakeHub, sock string, on bool) *Relay {
	t.Helper()
	flag := filepath.Join(t.TempDir(), "codex-channel")
	if on {
		require.NoError(t, os.WriteFile(flag, []byte("on\n"), 0o600))
	}
	return &Relay{
		Hub: &Hub{BaseURL: hub.srv.URL, Token: "t", HTTP: hub.srv.Client(), Machine: "mac1"},
		Dir: t.TempDir(), RunnerID: "r1", Logf: testLogf(t), Alive: func(int) bool { return true },
		// The look at the hub's build has its own tests (codex_tools_test.go).
		Codex: &CodexLink{Sock: sock, Flag: flag, tools: codexTools{next: utc.Now().Add(time.Hour)}},
	}
}

// An idle thread gets a new turn, an active one a steer into its running
// turn; each final answer comes back as that thread's reply, and the
// message is marked read once the turn took it.
func TestCodex_DeliversAndRepliesPerThread(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t-idle": "idle", "t-busy": "active"})
	hub := newFakeHub(t, []Leased{
		{ID: "m1", SessionID: "codex-t-idle", Text: "run the tests"},
		{ID: "m2", SessionID: "codex-t-busy", Text: "also lint"},
		{ID: "m3", SessionID: "codex-t-gone", Text: "nobody"},
	})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))

	assert.ElementsMatch(t, []string{"codex-t-idle", "codex-t-busy"}, hub.asked, "open threads are leased")
	assert.ElementsMatch(t, []Result{{"m1", Delivered}, {"m2", Delivered}, {"m3", Failed}}, hub.settled)
	require.Eventually(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.replies) == 2
	}, 8*time.Second, 20*time.Millisecond)
	assert.ElementsMatch(t, []string{"codex-t-idle: done: t-idle", "codex-t-busy: done: t-busy"}, hub.replies, "only the final answer, to its own thread")
	assert.ElementsMatch(t, []string{"m1", "m2"}, hub.seen)

	fc.mu.Lock()
	defer fc.mu.Unlock()
	assert.Contains(t, fc.calls, "turn/start t-idle")
	assert.Contains(t, fc.calls, "turn/steer t-busy")
	assert.NotContains(t, fc.calls, "turn/start t-busy", "a running turn is steered, not raced")
	assert.Contains(t, fc.texts[0], "(hero-msg:m")
}

// The daemon refusing the send is a definite "not sent": back to the queue.
func TestCodex_RefusedSendGoesBackToTheQueue(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.refuse["turn/start"] = true
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "x"}})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Failed}}, hub.settled)
	assert.Empty(t, hub.seen)
}

// Threads are announced with the machine label, and a closed thread ends
// its session; with the channel off nothing is read or announced.
func TestCodex_RegistersOnlyWhenOn(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	hub := newFakeHub(t, nil)
	off := codexRelay(t, hub, sock, false)
	require.NoError(t, off.Once(context.Background()))
	assert.Empty(t, hub.events)
	fc.mu.Lock()
	assert.Empty(t, fc.calls, "channel off: the daemon is not even asked")
	fc.mu.Unlock()

	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"codex-t1 Stop"}, hub.events, "an unchanged thread is announced once a minute, not every poll")
	assert.Equal(t, "mac1", hub.machine)

	fc.mu.Lock()
	delete(fc.threads, "t1")
	fc.mu.Unlock()
	require.NoError(t, r.Once(context.Background()))
	r.Codex.open.held["codex-t1"] = utc.Now().Add(-codexLetGo)
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"codex-t1 Stop", "codex-t1 SessionEnd"}, hub.events)
}
