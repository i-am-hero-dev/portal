package sessionrelay

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deadPID is a process that ran and ended.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	require.NoError(t, cmd.Run())
	return cmd.Process.Pid
}

// deliverThenRestart lets one relay deliver the messages, stops it as a runner
// restart does, and starts another on the same files.
func deliverThenRestart(t *testing.T, hub *fakeHub, dir, sockDir string, between func()) (second *Relay, pids chan int, state string) {
	t.Helper()
	state = filepath.Join(t.TempDir(), "relay-state.json")
	first := newReplyRelay(t, hub, dir)
	first.StatePath = state
	fakePeerPIDs(first)
	ctx, stop := context.WithCancel(context.Background())
	require.NoError(t, first.Once(ctx))
	stop()
	own := relaySocket(sockDir, os.Getpid())
	require.Eventually(t, func() bool { _, err := os.Stat(own); return os.IsNotExist(err) }, 8*time.Second, 5*time.Millisecond)
	if between != nil {
		between()
	}
	second = newReplyRelay(t, hub, dir)
	second.StatePath = state
	pids = fakePeerPIDs(second)
	ctx2, stop2 := context.WithCancel(context.Background())
	t.Cleanup(stop2)
	require.NoError(t, second.Once(ctx2))
	return second, pids, state
}

// A session answers a message it got before the restart: the answer is stored
// and names that message.
func TestRelay_AnswerAfterARestartIsStored(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 601, "s1", 1)
	other := fakeSession(t, dir, sock, 602, "s-never", 1)
	hub := newFakeHub(t, []Leased{{ID: "aaaaaaaaaaaaaaaaaaaaaaaa", SessionID: "s1", Text: "q", FromSession: "sA"}})
	r, pids, state := deliverThenRestart(t, hub, dir, sock, nil)

	sendFrame(t, r, pids, 602, other, "nobody wrote to me")
	sendFrame(t, r, pids, 602, peer, "not my socket")
	sendFrame(t, r, pids, 601, peer, "late answer")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
	time.Sleep(100 * time.Millisecond) // a wrongly accepted frame would have arrived by now
	hub.mu.Lock()
	assert.Equal(t, []string{"s1: late answer"}, hub.replies)
	assert.Equal(t, []string{"aaaaaaaaaaaaaaaaaaaaaaaa"}, hub.replyTo)
	hub.mu.Unlock()

	fi, err := os.Stat(state)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	b, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "tok-s1", "the session's key stays out of the file")
	assert.NotContains(t, string(b), "aaaaaaaa", "an answered message no longer waits")
}

// After /clear the socket serves another conversation; what the file says about
// it must not let that conversation answer for the old one.
func TestRelay_SocketOfAnotherSessionIsRefusedAfterARestart(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 603, "s-old", 1)
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "s-old", Text: "q"}})
	serves := func(sid string) {
		b, err := json.Marshal(map[string]any{"pid": 603, "sessionId": sid, "peerProtocol": 1, "messagingSocketPath": peer})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "603.json"), b, 0o600))
	}
	r, pids, _ := deliverThenRestart(t, hub, dir, sock, func() { serves("s-new") })
	sendFrame(t, r, pids, 603, peer, "from the new conversation")
	time.Sleep(200 * time.Millisecond)
	assert.Zero(t, replyCount(hub)())

	// Back in the old conversation the delivery still counts: the refusal was
	// about the session, not about a lost memory.
	serves("s-old")
	sendFrame(t, r, pids, 603, peer, "from the old conversation")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"m1"}, hub.replyTo)
}

// The message names the reply address of the runner that wrote it. The next
// runner has another pid, so it serves that address too.
func TestRelay_OldReplyAddressIsServed(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 604, "s1", 1)
	old := relaySocket(sock, deadPID(t))
	state := filepath.Join(t.TempDir(), "relay-state.json")
	require.NoError(t, writeState(state, &relayState{
		Delivered: map[string]deliveredTo{peer: {ID: "s1", PID: 604}},
		Pending:   map[string][]pendingMsg{"s1": {{ID: "m1", From: "sA"}}},
		Addrs:     []string{old},
	}))
	hub := newFakeHub(t, nil)
	r := newReplyRelay(t, hub, dir)
	r.StatePath = state
	pids := fakePeerPIDs(r)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	require.NoError(t, r.Once(ctx))

	conn, err := net.Dial("unix", old)
	require.NoError(t, err)
	pids <- 604
	_, err = fmt.Fprintf(conn, `{"type":"user","from":"uds:%s","message":{"role":"user","content":"to the old address"}}`+"\n", peer)
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"m1"}, hub.replyTo)
	assert.Equal(t, "uds:"+relaySocket(sock, os.Getpid()), r.from, "new messages carry the new address")
}

func TestOldAddrs(t *testing.T) {
	got := oldAddrs([]string{
		"/tmp/cc/iamhero-relay-1.sock", "/tmp/cc/iamhero-relay-1.sock", // twice
		"/tmp/cc/604.sock", "/etc/iamhero-relay-2.sock", "/tmp/cc/x/../iamhero-relay-3.sock",
		"/tmp/cc/iamhero-relay-4.sock", "/tmp/cc/iamhero-relay-5.sock",
	}, "/tmp/cc", "/tmp/cc/iamhero-relay-5.sock")
	assert.Equal(t, []string{"/tmp/cc/iamhero-relay-1.sock", "/tmp/cc/iamhero-relay-4.sock"}, got)

	many := make([]string, 0, maxOldAddrs+5)
	for i := range maxOldAddrs + 5 {
		many = append(many, relaySocket("/tmp/cc", i))
	}
	assert.Equal(t, many[5:], oldAddrs(many, "/tmp/cc", ""), "the newest ones")
}

// An address whose pid runs again is not opened now, but not forgotten: the
// next restart may serve it.
func TestRelay_AddressInUseIsKept(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	fakeSession(t, dir, sock, 606, "s1", 1)
	busy := relaySocket(sock, os.Getppid())
	state := filepath.Join(t.TempDir(), "relay-state.json")
	require.NoError(t, writeState(state, &relayState{Addrs: []string{busy}}))
	r := newReplyRelay(t, newFakeHub(t, nil), dir)
	r.StatePath = state
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	require.NoError(t, r.Once(ctx))
	_, err := os.Stat(busy)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Equal(t, []string{busy, relaySocket(sock, os.Getpid())}, r.state.Addrs)
}

// A broken file costs the memory of earlier deliveries, not the relay.
func TestRelay_BrokenStateFileStartsEmpty(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 605, "s1", 1)
	state := filepath.Join(t.TempDir(), "relay-state.json")
	require.NoError(t, os.WriteFile(state, []byte("{half"), 0o600))
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "s1", Text: "q"}})
	r := newReplyRelay(t, hub, dir)
	r.StatePath = state
	pids := fakePeerPIDs(r)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	require.NoError(t, r.Once(ctx))
	sendFrame(t, r, pids, 605, peer, "answer")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
}
