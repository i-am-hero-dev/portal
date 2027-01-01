package sessionrelay

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionchannel"
)

// fakePeerPIDs makes the relay's reply listener see the pids a test queues
// (one per connection, in dial order) instead of the test process's own.
func fakePeerPIDs(r *Relay) chan int {
	// Unbuffered: sendFrame hands the pid over only after its own dial, so
	// the connection that asks is the one that was just opened; a buffered
	// queue let parallel connection handlers take each other's pids.
	q := make(chan int)
	r.peerPID = func(net.Conn) (int, error) { return <-q, nil }
	return q
}

// sendFrame writes one SendMessage frame to the relay's reply socket as the
// process with the given pid.
func sendFrame(t *testing.T, r *Relay, pids chan int, pid int, from, text string) {
	t.Helper()
	r.mu.Lock()
	sock := strings.TrimPrefix(r.from, "uds:")
	r.mu.Unlock()
	require.NotEmpty(t, sock)
	conn, err := net.Dial("unix", sock)
	require.NoError(t, err)
	pids <- pid
	b, err := json.Marshal(map[string]any{"type": "user", "from": "uds:" + from, "message": map[string]string{"role": "user", "content": text}})
	require.NoError(t, err)
	_, err = conn.Write(append(b, '\n'))
	require.NoError(t, err)
	require.NoError(t, conn.Close())
}

func newReplyRelay(t *testing.T, hub *fakeHub, dir string) *Relay {
	t.Helper()
	return &Relay{
		Hub: &Hub{BaseURL: hub.srv.URL, Token: "t", HTTP: hub.srv.Client()}, Dir: dir, RunnerID: "r1", Logf: testLogf(t), Alive: func(int) bool { return true },
		Push: func(sessionchannel.SocketTarget, string) error { return nil },
	}
}

func replyCount(hub *fakeHub) func() int {
	return func() int {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.replies)
	}
}

// Two sessions asked B in turn; B's late answer for the first asker must not
// be stored as an answer to the second one. Without a quoted id the relay
// sends none, so the hub's guard decides; a quoted id of a pending message
// is used as given.
func TestRelay_ReversedAnswersNeverReachTheWrongSender(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 401, "sB", 1)
	hub := newFakeHub(t, []Leased{
		{ID: "aaaaaaaaaaaaaaaaaaaaaaaa", SessionID: "sB", Text: "q from A", FromSession: "sA"},
		{ID: "cccccccccccccccccccccccc", SessionID: "sB", Text: "q from C", FromSession: "sC"},
	})
	r := newReplyRelay(t, hub, dir)
	pids := fakePeerPIDs(r)
	require.NoError(t, r.Once(context.Background()))

	// Unmarked answer while two senders wait: no id.
	sendFrame(t, r, pids, 401, peer, "answer, unmarked")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{""}, hub.replyTo)

	// The batch is settled: a further unmarked answer has nothing to name.
	sendFrame(t, r, pids, 401, peer, "answer, nothing pending")
	require.Eventually(t, func() bool { return replyCount(hub)() == 2 }, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, "", hub.replyTo[1])
}

func TestRelay_QuotedIDIsUsedAndTheOtherAskerStaysPending(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 402, "sB", 1)
	a, c := "aaaaaaaaaaaaaaaaaaaaaaaa", "cccccccccccccccccccccccc"
	hub := newFakeHub(t, []Leased{
		{ID: a, SessionID: "sB", Text: "q from A", FromSession: "sA"},
		{ID: c, SessionID: "sB", Text: "q from C", FromSession: "sC"},
	})
	r := newReplyRelay(t, hub, dir)
	pids := fakePeerPIDs(r)
	require.NoError(t, r.Once(context.Background()))

	// The late answer for A, in reverse order, names A's message.
	sendFrame(t, r, pids, 402, peer, "for A (hero-msg:"+a+")")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
	// A quoted id that is not pending is not trusted; only C waits now, so
	// the unmarked answer is C's (one message pending).
	sendFrame(t, r, pids, 402, peer, "for C")
	require.Eventually(t, func() bool { return replyCount(hub)() == 2 }, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{a, c}, hub.replyTo)
}

func TestRelay_AnswerToOneAskerWithSeveralMessages(t *testing.T) {
	r := &Relay{}
	s := Session{ID: "sB"}
	s.Target.Path = "/x/b.sock"
	r.noteDelivery(s, "m1", "sA")
	r.noteDelivery(s, "m2", "sA")
	assert.Equal(t, "m2", r.answerTo("sB", "done"), "all from one sender: the newest of theirs")

	r.noteDelivery(s, "m3", "sA")
	r.noteDelivery(s, "m4", "")
	assert.Empty(t, r.answerTo("sB", "done"), "an owner message among them: ambiguous")

	r.noteDelivery(s, "m5", "sA")
	r.noteDelivery(s, "m6", "sC")
	assert.Empty(t, r.answerTo("sB", "done"), "two senders: ambiguous")
	assert.Empty(t, r.answerTo("sB", "(hero-msg:ffffffffffffffffffffffff)"), "an unknown quoted id is not used")
}

// Two sessions both got a message. A frame that claims the other session's
// socket but comes from this session's process is dropped; only the process
// that owns the socket's session can answer for it.
func TestRelay_FrameClaimingAnotherSessionIsDropped(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	p1 := fakeSession(t, dir, sock, 501, "s1", 1)
	p2 := fakeSession(t, dir, sock, 502, "s2", 1)
	hub := newFakeHub(t, []Leased{
		{ID: "m1", SessionID: "s1", Text: "hi 1"},
		{ID: "m2", SessionID: "s2", Text: "hi 2"},
	})
	r := newReplyRelay(t, hub, dir)
	pids := fakePeerPIDs(r)
	require.NoError(t, r.Once(context.Background()))

	sendFrame(t, r, pids, 501, p2, "s1 pretends to be s2")
	sendFrame(t, r, pids, 502, p1, "s2 pretends to be s1")
	sendFrame(t, r, pids, 0, p1, "unknown sender")
	sendFrame(t, r, pids, 502, p2, "s2 really")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 20*time.Millisecond)
	time.Sleep(100 * time.Millisecond) // a wrongly accepted frame would have arrived by now
	hub.mu.Lock()
	defer hub.mu.Unlock()
	assert.Equal(t, []string{"s2: s2 really"}, hub.replies)
}
