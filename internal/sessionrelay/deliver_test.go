package sessionrelay

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionchannel"
)

// changeSession rewrites <pid>.json with another session id, as /clear or
// a resume does inside the same process and socket.
func changeSession(t *testing.T, dir string, pid int, sock, sid string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"pid": pid, "sessionId": sid, "peerProtocol": 1, "messagingSocketPath": sock})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", pid)), b, 0o600))
}

func claudeRelay(hub *fakeHub, dir string, push func(sessionchannel.SocketTarget, string) error) *Relay {
	return &Relay{
		Hub: &Hub{BaseURL: hub.srv.URL, Token: "t", HTTP: hub.srv.Client()}, Dir: dir, RunnerID: "r1",
		Logf: func(string, ...any) {}, Alive: func(int) bool { return true }, Push: push,
	}
}

// /clear changes the session id behind the same pid and socket while the
// lease call is in flight: the old conversation's message is not written
// into the new one; it goes back to the queue.
func TestRelay_SessionChangedDuringLeaseIsNotWritten(t *testing.T) {
	dir, sockDir := t.TempDir(), shortDir(t)
	sock := fakeSession(t, dir, sockDir, 501, "old", 1)
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "old", Text: "for the old chat"}})
	hub.onLease = func() { changeSession(t, dir, 501, sock, "new") }
	pushed := 0
	r := claudeRelay(hub, dir, func(sessionchannel.SocketTarget, string) error { pushed++; return nil })

	require.NoError(t, r.Once(context.Background()))
	assert.Zero(t, pushed, "nothing written into the new conversation")
	assert.Equal(t, []Result{{"m1", Failed}}, hub.settled)
}

// A slow Claude write does not hold back another adapter's message: the Pi
// message is settled while the Claude push is still blocked.
func TestRelay_SlowAdapterDoesNotDelaySettleOfOthers(t *testing.T) {
	dir, sockDir, piDir := t.TempDir(), shortDir(t), piEnv(t, "/w")
	fakeSession(t, dir, sockDir, 511, "slow", 1)
	newFakePi(t, piDir, 512, "fast", false, "ok")
	hub := newFakeHub(t, []Leased{
		{ID: "m1", SessionID: "slow", Text: "claude"},
		{ID: "m2", SessionID: "pi-fast", Text: "pi"},
	})
	release := make(chan struct{})
	r := claudeRelay(hub, dir, func(sessionchannel.SocketTarget, string) error { <-release; return nil })
	r.Pi = &PiLink{Dir: piDir}

	done := make(chan error, 1)
	go func() { done <- r.Once(context.Background()) }()
	require.Eventually(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.settled) == 1 && hub.settled[0] == Result{"m2", Delivered}
	}, 3*time.Second, 10*time.Millisecond, "Pi settled before the Claude write returned")
	close(release)
	require.NoError(t, <-done)
	assert.ElementsMatch(t, []Result{{"m1", Delivered}, {"m2", Delivered}}, hub.settled)
}

// A write that comes after the lease is too old is refused: the hub may
// have handed the message to another runner already.
func TestRelay_OldLeaseIsNotWritten(t *testing.T) {
	dir, sockDir := t.TempDir(), shortDir(t)
	fakeSession(t, dir, sockDir, 521, "a", 1)
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "a", Text: "first"}, {ID: "m2", SessionID: "a", Text: "second"}})
	var mu sync.Mutex
	var pushed []string
	r := claudeRelay(hub, dir, func(_ sessionchannel.SocketTarget, text string) error {
		mu.Lock()
		pushed = append(pushed, text)
		mu.Unlock()
		time.Sleep(120 * time.Millisecond)
		return nil
	})
	r.LeaseSafe = 60 * time.Millisecond

	require.NoError(t, r.Once(context.Background()))
	assert.Len(t, pushed, 1, "the second write came after the lease was too old")
	assert.Equal(t, []Result{{"m1", Delivered}, {"m2", Failed}}, hub.settled)
}

// Two sessions are registered; /clear changes one of them while it
// answers. Its answer is dropped, the other session's still goes through.
func TestRelay_ReplyAfterSessionChangeIsDropped(t *testing.T) {
	dir, sockDir := t.TempDir(), shortDir(t)
	p1 := fakeSession(t, dir, sockDir, 531, "s1", 1)
	p2 := fakeSession(t, dir, sockDir, 532, "s2", 1)
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "s1", Text: "a"}, {ID: "m2", SessionID: "s2", Text: "b"}})
	r := claudeRelay(hub, dir, func(sessionchannel.SocketTarget, string) error { return nil })
	pids := fakePeerPIDs(r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, r.Once(ctx))
	r.mu.Lock()
	from := r.from
	r.mu.Unlock()
	require.NotEmpty(t, from)

	changeSession(t, dir, 531, p1, "s1-new")
	send := func(peer, text string) {
		conn, err := net.Dial("unix", strings.TrimPrefix(from, "uds:"))
		require.NoError(t, err)
		pids <- map[string]int{p1: 531, p2: 532}[peer]
		b, err := json.Marshal(map[string]any{"type": "user", "from": "uds:" + peer, "message": map[string]string{"role": "user", "content": text}})
		require.NoError(t, err)
		_, err = conn.Write(append(b, '\n'))
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	}
	send(p1, "answer of the new chat")
	send(p2, "answer of s2")
	require.Eventually(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.replies) >= 1
	}, 2*time.Second, 20*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	assert.Equal(t, []string{"s2: answer of s2"}, hub.replies)
}
