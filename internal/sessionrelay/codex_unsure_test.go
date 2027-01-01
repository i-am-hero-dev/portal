package sessionrelay

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// unconfirmed writes m1 of session sA into the idle thread t1. With taken Codex
// starts its turn, but the confirmation does not come back.
func unconfirmed(t *testing.T, taken bool) (*fakeCodex, *fakeHub, *Relay) {
	t.Helper()
	old := callTimeout
	callTimeout = 300 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.hold, fc.lost, fc.hang["turn/start"] = true, taken, !taken
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "review it", FromSession: "sA"}})
	r := codexRelay(t, hub, sock, true)
	r.StatePath = filepath.Join(t.TempDir(), "relay-state.json")
	require.NoError(t, r.Once(context.Background()))
	require.Equal(t, []Result{{"m1", Uncertain}}, hub.settled)
	require.Equal(t, 1, awaited(r))
	fc.mu.Lock()
	fc.lost = false
	fc.mu.Unlock()
	return fc, hub, r
}

// again is the next poll, once the pause after a failed look is over.
func again(t *testing.T, r *Relay) {
	t.Helper()
	r.awaitPause.resumed("m1")
	require.NoError(t, r.Once(context.Background()))
}

func TestCodex_UnconfirmedWriteThatStartedATurn(t *testing.T) {
	for _, ended := range []bool{false, true} {
		fc, hub, r := unconfirmed(t, true)
		if ended {
			fc.finish("t1", "looks good")
		}
		again(t, r)
		if !ended {
			require.Eventually(t, func() bool {
				owner, known := r.turnOwner("turn-new")
				return known && owner == "session:sA" && fc.called("thread/turns/list") >= 3
			}, 8*time.Second, 5*time.Millisecond, "found and joined")
			fc.finish("t1", "looks good")
		}
		oneReply(t, r, hub, "codex-t1: looks good")
		assert.Equal(t, 1, fc.called("turn/start"), "the message is not sent again")
	}
}

// The runner stops while codex takes the message.
func TestCodex_StoppedDuringTheWriteStillAnswers(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.hold = true
	state := filepath.Join(t.TempDir(), "relay-state.json")
	var left []byte
	fc.onWrite = func() { left, _ = os.ReadFile(state) }
	first := codexRelay(t, newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "q", FromSession: "sA"}}), sock, true)
	first.StatePath = state
	require.NoError(t, first.Once(context.Background()))
	fc.drop()
	require.Eventually(t, func() bool { return !waits(first) }, 8*time.Second, 5*time.Millisecond)
	fc.finish("t1", "looks good")

	require.NoError(t, os.WriteFile(state, left, 0o600)) //nolint:gosec // the test's own file
	hub := newFakeHub(t, nil)
	next := codexRelay(t, hub, sock, true)
	next.StatePath = state
	require.NoError(t, next.Once(context.Background()))
	oneReply(t, next, hub, "codex-t1: looks good")
}

// m1 was to join the turn that m0 started. The summary of a turn does not show
// such a message, the turn's items do.
func TestCodex_UnconfirmedSteerIsFoundInTheTurn(t *testing.T) {
	old := callTimeout
	callTimeout = 300 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.hold = true
	hub := newFakeHub(t, []Leased{{ID: "m0", SessionID: "codex-t1", Text: "start", FromSession: "sA"}})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	fc.mu.Lock()
	fc.lost = true
	fc.mu.Unlock()
	hub.mu.Lock()
	hub.msgs = []Leased{{ID: "m1", SessionID: "codex-t1", Text: "and this", FromSession: "sA"}}
	hub.mu.Unlock()
	require.NoError(t, r.Once(context.Background()))
	require.Equal(t, []Result{{"m0", Delivered}, {"m1", Uncertain}}, hub.settled)
	fc.finish("t1", "both done")
	again(t, r)
	require.Eventually(t, func() bool { return replyCount(hub)() == 2 && awaited(r) == 0 }, 8*time.Second, 10*time.Millisecond)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	assert.ElementsMatch(t, []string{"m0", "m1"}, hub.replyTo)
	assert.Equal(t, 1, fc.called("thread/items/list"))
}

// The turn ended before codex took the message that was to join it.
func TestCodex_UnconfirmedSteerThatNeverArrived(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.started["t1"] = "turn-new"
	hub := newFakeHub(t, nil)
	r := codexRelay(t, hub, sock, true)
	r.state.Awaited = map[string]awaitedMsg{"m1": {
		SessionID: "codex-t1", Turn: "turn-new", Unsure: true, Sender: "owner", Since: utc.Now().Add(-unsureFor - time.Minute),
	}}
	r.Codex.resumeAnswers(context.Background(), r)
	require.Eventually(t, func() bool { return awaited(r) == 0 }, 8*time.Second, 5*time.Millisecond)
	assert.Zero(t, replyCount(hub)(), "the turn's answer is not for m1")
}

// A message that codex never took: looked for while it may still come, then
// given up without an answer.
func TestCodex_UnconfirmedWriteThatNeverArrived(t *testing.T) {
	fc, hub, r := unconfirmed(t, false)
	age := func(d time.Duration, status string) {
		r.mu.Lock()
		a := r.state.Awaited["m1"]
		a.Since = utc.Now().Add(-d)
		r.state.Awaited["m1"] = a
		r.mu.Unlock()
		fc.mu.Lock()
		fc.threads["t1"] = status
		fc.mu.Unlock()
		again(t, r)
		require.Eventually(t, func() bool { return !waits(r) }, 8*time.Second, 5*time.Millisecond)
	}
	age(time.Minute, "idle")
	assert.Equal(t, 1, awaited(r), "a busy daemon may take it later")
	age(unsureFor+time.Minute, "active")
	assert.Equal(t, 1, awaited(r), "a turn runs")
	age(unsureFor+time.Minute, "idle")
	assert.Zero(t, awaited(r))
	assert.Zero(t, replyCount(hub)())
}

// Until the turn is found, a running one may be the turn of m1: nobody else's
// message joins it, or its answer would go to two senders.
func TestCodex_NobodyJoinsATurnThatMayBeAnothers(t *testing.T) {
	fc, _, r := unconfirmed(t, true)
	got := r.Codex.deliver(context.Background(), r, Leased{ID: "m2", SessionID: "codex-t1", Text: "from the owner"})
	assert.Equal(t, Failed, got)
	assert.Zero(t, fc.called("turn/steer"))
	assert.Equal(t, 1, awaited(r), "m1 only")

	r.mu.Lock()
	a := r.state.Awaited["m1"]
	a.Since = utc.Now().Add(-unsureFor)
	r.state.Awaited["m1"] = a
	r.mu.Unlock()
	assert.False(t, r.mayBeOthers("codex-t1", "m2", "owner"), "the owner does not wait for ever")
}

// A later prompt that quotes the marker is not the message.
func TestAgentItem_MarkerIsTheEndOfThePrompt(t *testing.T) {
	item := func(kind, text string) agentItem {
		content, err := json.Marshal(userItem(text)["content"])
		require.NoError(t, err)
		return agentItem{Type: kind, Content: content}
	}
	assert.True(t, item("userMessage", codexBody("q", "m1")).asks("m1"))
	assert.False(t, item("userMessage", codexBody("what about (hero-msg:m1)", "m2")).asks("m1"))
	assert.False(t, item("agentMessage", codexBody("q", "m1")).asks("m1"))
}
