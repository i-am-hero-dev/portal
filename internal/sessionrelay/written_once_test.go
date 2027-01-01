package sessionrelay

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionchannel"
	"iamhero.dev/pkg/utc"
)

// The same for a Claude session, also when the first write broke off.
func TestRelay_LeasedAgainIsNotWrittenTwice(t *testing.T) {
	for _, outcome := range []string{Delivered, Uncertain} {
		dir, sock := t.TempDir(), shortDir(t)
		fakeSession(t, dir, sock, 607, "s1", 1)
		msg := Leased{ID: "m1", SessionID: "s1", Text: "q"}
		hub := newFakeHub(t, []Leased{msg})
		hub.unrecorded = true
		state := filepath.Join(t.TempDir(), "relay-state.json")
		writes := 0
		for range 2 {
			r := newReplyRelay(t, hub, dir)
			r.StatePath = state
			r.Push = func(sessionchannel.SocketTarget, string) error {
				writes++
				if outcome == Uncertain {
					return errors.New("broke off")
				}
				return nil
			}
			ctx, stop := context.WithCancel(context.Background())
			require.NoError(t, r.Once(ctx))
			stop()
			hub.mu.Lock()
			hub.msgs = []Leased{msg}
			hub.mu.Unlock()
		}
		assert.Equal(t, 1, writes)
		assert.Equal(t, []Result{{"m1", outcome}, {"m1", outcome}}, hub.settled)
	}
}

// The runner stops in the middle of the write: nobody knows whether the message
// arrived, so it is reported uncertain and not written again.
func TestRelay_StoppedDuringTheWrite(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	fakeSession(t, dir, sock, 608, "s1", 1)
	fc, codexSock := newFakeCodex(t, map[string]string{"t1": "idle"})
	claude, codex := Leased{ID: "m1", SessionID: "s1", Text: "q"}, Leased{ID: "m2", SessionID: "codex-t1", Text: "q"}
	state := filepath.Join(t.TempDir(), "relay-state.json")
	atWrite := map[string][]byte{}
	keep := func(id string) {
		b, err := os.ReadFile(state)
		require.NoError(t, err)
		atWrite[id] = b
	}

	r := newReplyRelay(t, newFakeHub(t, nil), dir)
	r.StatePath = state
	r.Push = func(sessionchannel.SocketTarget, string) error { keep("m1"); return nil }
	r.Codex = &CodexLink{Sock: codexSock}
	fc.onWrite = func() { keep("m2") }
	fc.hold = true // the end of the turn makes r write its state once more, under the loop below
	live, ok := readSession(dir, "608.json", 608, r.Alive)
	require.True(t, ok)
	require.Equal(t, Delivered, r.deliver(map[string]Session{"s1": live}, claude, ""))
	require.Equal(t, Delivered, r.Codex.deliver(context.Background(), r, codex))

	for id, left := range atWrite {
		require.NoError(t, os.WriteFile(state, left, 0o600)) //nolint:gosec // the test's own file
		next := &Relay{Logf: testLogf(t), StatePath: state}
		next.loadState()
		got := next.guarded(utc.Now(), Leased{ID: id}, func(Leased) string {
			t.Errorf("%s was written again", id)
			return Delivered
		})
		assert.Equal(t, Uncertain, got, id)
	}
	assert.Len(t, atWrite, 2)
}

// A message that surely did not arrive is written when it comes again.
func TestGuarded_FailedWriteIsTriedAgain(t *testing.T) {
	r := &Relay{Logf: testLogf(t)}
	m := Leased{ID: "m1"}
	require.Equal(t, Failed, r.guarded(utc.Now(), m, func(Leased) string { r.noteWritten("m1", Uncertain); return Failed }))
	assert.Equal(t, Delivered, r.guarded(utc.Now(), m, func(Leased) string { return Delivered }))
}

// A hub that never recorded the outcome does not make the file grow for ever.
func TestNoteWritten_ForgetsWhatTheHubForgot(t *testing.T) {
	r := &Relay{Logf: testLogf(t)}
	r.state.Written = map[string]writtenMsg{"old": {Outcome: Delivered, At: utc.Now().Add(-writtenFor - time.Minute)}}
	r.noteWritten("new", Delivered)
	assert.Len(t, r.state.Written, 1)
	assert.Contains(t, r.state.Written, "new")
}

// A wait for a session that is gone does not stay in the file.
func TestTakeBroken_ForgetsOldOnes(t *testing.T) {
	r := &Relay{Logf: testLogf(t), StatePath: filepath.Join(t.TempDir(), "relay-state.json")}
	r.state.Awaited = map[string]awaitedMsg{
		"old": {SessionID: "pi-gone", Since: utc.Now().Add(-outboxGiveUp - time.Minute)},
		"new": {SessionID: "pi-gone", Since: utc.Now()},
	}
	assert.Empty(t, r.takeBroken(PiPrefix, func(string) bool { return false }))
	again := &Relay{Logf: testLogf(t), StatePath: r.StatePath}
	again.loadState()
	assert.Len(t, again.state.Awaited, 1)
	assert.Contains(t, again.state.Awaited, "new")
}
