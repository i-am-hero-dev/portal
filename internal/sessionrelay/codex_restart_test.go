package sessionrelay

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// codexCutOff lets a relay write m1 of session sA into the idle thread t1,
// whose turn goes on, and then ends that relay before the hub recorded the
// delivery. The returned function starts
// the next one on the same files.
func codexCutOff(t *testing.T) (fc *fakeCodex, hub *fakeHub, next func() *Relay) {
	t.Helper()
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.hold = true
	hub = newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "review it", FromSession: "sA"}})
	hub.unrecorded = true
	state := filepath.Join(t.TempDir(), "relay-state.json")
	next = func() *Relay {
		r := codexRelay(t, hub, sock, true)
		r.StatePath = state
		return r
	}
	first := next()
	require.NoError(t, first.Once(context.Background()))
	require.Equal(t, []Result{{"m1", Delivered}}, hub.settled)
	fc.drop()
	require.Eventually(t, func() bool { return !waits(first) }, 8*time.Second, 5*time.Millisecond)
	return fc, hub, next
}

func waits(r *Relay) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.watched) > 0
}

func awaited(r *Relay) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.state.Awaited)
}

// oneReply waits for the answer and checks that it is the only one.
func oneReply(t *testing.T, r *Relay, hub *fakeHub, want string) {
	t.Helper()
	require.Eventually(t, func() bool { return replyCount(hub)() > 0 && awaited(r) == 0 }, 8*time.Second, 10*time.Millisecond)
	require.NoError(t, r.Once(context.Background()))
	time.Sleep(50 * time.Millisecond) // a second reply would have arrived by now
	hub.mu.Lock()
	defer hub.mu.Unlock()
	assert.Equal(t, []string{want}, hub.replies)
	assert.Equal(t, []string{"m1"}, hub.replyTo)
}

// The turn goes on over the restart: the next relay waits for its end, and
// knows whose turn it is.
func TestCodex_TurnEndsAfterTheRestart(t *testing.T) {
	fc, hub, next := codexCutOff(t)
	r := next()
	require.NoError(t, r.Once(context.Background()))
	owner, known := r.turnOwner("turn-new")
	assert.True(t, known)
	assert.Equal(t, "session:sA", owner)
	require.Eventually(t, func() bool { return fc.called("thread/turns/list") >= 3 }, 8*time.Second, 5*time.Millisecond, "joined, and looked again")
	assert.Zero(t, replyCount(hub)())
	fc.finish("t1", "looks good")
	oneReply(t, r, hub, "codex-t1: looks good")
	assert.Equal(t, 1, fc.called("turn/start"), "the message is not sent again")
}

// The turn ended while no relay ran, and the person went on in the terminal:
// the answer is read from the history. The thread is not opened for it.
func TestCodex_TurnEndedWhileNoRelayRan(t *testing.T) {
	fc, hub, next := codexCutOff(t)
	fc.finish("t1", "looks good")
	fc.mu.Lock()
	fc.later = turnPage + 3
	fc.mu.Unlock()
	r := next()
	require.NoError(t, r.Once(context.Background()))
	oneReply(t, r, hub, "codex-t1: looks good")
	assert.Equal(t, 1, fc.called("thread/resume"), "only the delivery joined the thread")
}

// The daemon is gone for a moment: the same relay takes the wait up again.
func TestCodex_LostConnectionIsTakenUpAgain(t *testing.T) {
	fc, hub, next := codexCutOff(t)
	r := next()
	sock := r.Codex.Sock
	r.Codex.Sock = sock + ".gone"
	require.NoError(t, r.Once(context.Background()))
	require.Eventually(t, func() bool { return !waits(r) }, 8*time.Second, 5*time.Millisecond)
	assert.True(t, r.awaitPause.paused("m1", utc.Now()), "not tried at every poll")
	assert.Equal(t, 1, awaited(r))
	owner, known := r.turnOwner("turn-new")
	assert.True(t, known, "the owner of iamhero cannot join the turn meanwhile")
	assert.Equal(t, "session:sA", owner)
	r.Codex.Sock = sock
	r.awaitPause.resumed("m1")
	fc.finish("t1", "looks good")
	require.NoError(t, r.Once(context.Background()))
	oneReply(t, r, hub, "codex-t1: looks good")
}

// What ends a wait without an answer: a folder taken off the list, a turn the
// thread no longer has, a message older than a day.
func TestCodex_WaitsThatAreGivenUp(t *testing.T) {
	for name, change := range map[string]func(*fakeCodex, *Relay){
		"folder": func(_ *fakeCodex, r *Relay) { r.Codex.Cwds = []string{"/other"} },
		"turn":   func(fc *fakeCodex, _ *Relay) { fc.mu.Lock(); fc.started["t1"] = "turn-x"; fc.mu.Unlock() },
		"old": func(_ *fakeCodex, r *Relay) {
			r.stateOnce.Do(r.loadState)
			a := r.state.Awaited["m1"]
			a.Since = utc.Now().Add(-outboxGiveUp - time.Minute)
			r.state.Awaited["m1"] = a
		},
	} {
		t.Run(name, func(t *testing.T) {
			fc, hub, next := codexCutOff(t)
			fc.finish("t1", "looks good")
			r := next()
			change(fc, r)
			require.NoError(t, r.Once(context.Background()))
			require.Eventually(t, func() bool { return awaited(r) == 0 }, 8*time.Second, 5*time.Millisecond)
			assert.Zero(t, replyCount(hub)())
		})
	}
}

// leaseAgain has the hub hand out m1 once more, and checks that it is settled
// and not written a second time.
func leaseAgain(t *testing.T, r *Relay, fc *fakeCodex, hub *fakeHub) {
	t.Helper()
	hub.mu.Lock()
	hub.settled, hub.unrecorded = nil, false
	hub.msgs = []Leased{{ID: "m1", SessionID: "codex-t1", Text: "review it", FromSession: "sA"}}
	hub.mu.Unlock()
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Delivered}}, hub.settled)
	fc.mu.Lock()
	assert.Len(t, fc.texts, 1)
	fc.mu.Unlock()
	_, ok := r.writtenAs("m1")
	assert.False(t, ok, "recorded by the hub: no longer remembered")
}

func TestCodex_LeasedAgainWhileTheTurnRuns(t *testing.T) {
	fc, hub, next := codexCutOff(t)
	r := next()
	leaseAgain(t, r, fc, hub)
	fc.finish("t1", "looks good")
	oneReply(t, r, hub, "codex-t1: looks good")
}

// The answer is back before the hub hands the message out again.
func TestCodex_LeasedAgainAfterTheAnswer(t *testing.T) {
	fc, hub, next := codexCutOff(t)
	fc.finish("t1", "looks good")
	r := next()
	require.NoError(t, r.Once(context.Background()))
	oneReply(t, r, hub, "codex-t1: looks good")
	r = next() // and one more restart in between
	leaseAgain(t, r, fc, hub)
	oneReply(t, r, hub, "codex-t1: looks good")
}
