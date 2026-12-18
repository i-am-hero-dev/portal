package sessionrelay

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callsFor lists the daemon calls that named the thread.
func (f *fakeCodex) callsFor(tid string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasSuffix(c, " "+tid) {
			out = append(out, c)
		}
	}
	return out
}

// Two threads in one folder cannot be told apart by folder; the message
// goes by the thread id and nothing of the other thread is read or written.
func TestCodex_TwoThreadsInOneFolderOnlyTargetIsTouched(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle", "t2": "idle"})
	fc.cwd["t1"], fc.cwd["t2"] = "/w/shared", "/w/shared"
	r := codexRelay(t, newFakeHub(t, nil), sock, true)
	r.Codex.Cwds = []string{"/w/shared"}

	got := r.Codex.deliver(context.Background(), r, Leased{ID: "m1", SessionID: "codex-t2", Text: "x"})
	assert.Equal(t, Delivered, got)
	assert.Empty(t, fc.callsFor("t1"), "the other thread is not read, resumed or written")
	assert.Contains(t, fc.callsFor("t2"), "turn/start t2")
}

// A thread outside the configured folders is never written to, even when
// a message names it.
func TestCodex_ThreadOutsideFoldersIsNotWritten(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	r := codexRelay(t, newFakeHub(t, nil), sock, true)
	r.Codex.Cwds = []string{"/elsewhere"}

	got := r.Codex.deliver(context.Background(), r, Leased{ID: "m1", SessionID: "codex-t1", Text: "x"})
	assert.Equal(t, Failed, got)
	assert.NotContains(t, fc.callsFor("t1"), "turn/start t1")
}

// The folders file is what the CLI writes; the link reads it on each use.
func TestCodex_FoldersFileLimitsThreads(t *testing.T) {
	_, sock := newFakeCodex(t, map[string]string{"t1": "idle", "t2": "idle"})
	r := codexRelay(t, newFakeHub(t, nil), sock, true)
	r.Codex.FoldersFile = CodexFoldersPath(t.TempDir())
	require.Len(t, r.Codex.threads(context.Background()), 2, "no file: no limit")
	require.NoError(t, SetCodexFolders(r.Codex.FoldersFile, []string{"/w/t2"}))
	ts := r.Codex.threads(context.Background())
	require.Len(t, ts, 1)
	assert.Equal(t, "t2", ts[0].ID)
	require.NoError(t, SetCodexFolders(r.Codex.FoldersFile, nil))
	assert.Len(t, r.Codex.threads(context.Background()), 2)
}

// Two senders message one running turn: the second is not steered in
// (failed, back to the queue), and each sender gets only the answer to
// the turn its own message started or joined.
func TestCodex_TwoSendersNeverShareATurn(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t-busy": "idle"})
	fc.hold = true
	h := newReplyHub(t, []Leased{
		{ID: "m1", SessionID: "codex-t-busy", Text: "from A", FromSession: "A"},
		{ID: "m2", SessionID: "codex-t-busy", Text: "from C", FromSession: "C"},
	})
	r := relayFor(t, h, sock)
	require.NoError(t, r.Once(context.Background()))
	h.mu.Lock()
	assert.ElementsMatch(t, []Result{{"m1", Delivered}, {"m2", Failed}}, h.settled)
	h.mu.Unlock()
	fc.mu.Lock()
	require.Len(t, fc.texts, 1, "C's text was not steered into A's turn")
	assert.Contains(t, fc.texts[0], "from A")
	fc.mu.Unlock()

	fc.finish("t-busy", "answer for A")
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.replies["m1"] != ""
	}, 3*time.Second, 20*time.Millisecond)

	// The hub hands m2 out again after the turn ended: now it starts its own turn.
	h.mu.Lock()
	h.msgs = []Leased{{ID: "m2", SessionID: "codex-t-busy", Text: "from C", FromSession: "C"}}
	h.mu.Unlock()
	require.NoError(t, r.Once(context.Background()))
	fc.finish("t-busy", "answer for C")
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.replies["m2"] != ""
	}, 3*time.Second, 20*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	assert.Equal(t, map[string]string{"m1": "answer for A", "m2": "answer for C"}, h.replies)
}

// A resume that outlasts the lease deadline fails the message before any
// write: the deadline is on the preparatory calls.
func TestCodex_ResumePastLeaseIsFailedWithoutWrite(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.delay["thread/resume"] = 600 * time.Millisecond
	r := codexRelay(t, newFakeHub(t, nil), sock, true)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	got := r.Codex.deliver(ctx, r, Leased{ID: "m1", SessionID: "codex-t1", Text: "x"})
	assert.Equal(t, Failed, got)
	time.Sleep(700 * time.Millisecond) // let the slow resume finish on the daemon
	assert.NotContains(t, strings.Join(fc.callsFor("t1"), ","), "turn/")
}

// A resume that returns just inside the deadline still must not write when
// too little of the lease is left to settle.
func TestCodex_NoWriteWhenLeaseIsAboutToRunOut(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.delay["thread/resume"] = 300 * time.Millisecond
	old := codexWriteRoom
	codexWriteRoom = 400 * time.Millisecond
	t.Cleanup(func() { codexWriteRoom = old })
	r := codexRelay(t, newFakeHub(t, nil), sock, true)
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	got := r.Codex.deliver(ctx, r, Leased{ID: "m1", SessionID: "codex-t1", Text: "x"})
	assert.Equal(t, Failed, got)
	assert.NotContains(t, strings.Join(fc.callsFor("t1"), ","), "turn/")
}

// Through the relay: the lease deadline (LeaseSafe) reaches the Codex RPCs.
func TestCodex_RelayLeaseDeadlineFailsSlowResume(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "x"}})
	r := codexRelay(t, hub, sock, true)
	r.LeaseSafe = 300 * time.Millisecond
	fc.mu.Lock()
	fc.delay["thread/resume"] = 600 * time.Millisecond
	fc.mu.Unlock()
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []Result{{"m1", Failed}}, hub.settled)
	assert.NotContains(t, strings.Join(fc.callsFor("t1"), ","), "turn/")
}

// Whole path, discovery included: two TUIs in one folder are announced as
// two sessions without any thread/read, and a message for t2 reads and
// writes only t2.
func TestCodex_RelayTwoThreadsInOneFolderDiscoveryAndDelivery(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle", "t2": "idle"})
	fc.cwd["t1"], fc.cwd["t2"] = "/w/shared", "/w/shared"
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t2", Text: "x"}})
	r := codexRelay(t, hub, sock, true)
	r.Codex.Cwds = []string{"/w/shared"}

	require.NoError(t, r.Once(context.Background()))

	assert.ElementsMatch(t, []string{"codex-t1", "codex-t2"}, hub.asked)
	hub.mu.Lock()
	assert.ElementsMatch(t, []string{"codex-t1 Stop", "codex-t2 Stop"}, hub.events, "both announced as their own sessions")
	assert.Equal(t, []Result{{"m1", Delivered}}, hub.settled)
	hub.mu.Unlock()

	assert.Empty(t, fc.callsFor("t1"), "t1 is neither read, resumed nor written")
	t2 := fc.callsFor("t2")
	assert.Equal(t, 1, countOf(t2, "thread/read t2"), "t2 is read once, for its own delivery")
	assert.Contains(t, t2, "turn/start t2")
	assert.NotContains(t, strings.Join(fc.callsFor("t1"), ","), "turn/")
	fc.mu.Lock()
	defer fc.mu.Unlock()
	assert.Equal(t, 1, countOf(fc.calls, "thread/list "), "one list call, not a read per thread")
	assert.Equal(t, 1, countOf(fc.calls, "thread/read t2"))
	assert.Zero(t, countOf(fc.calls, "thread/read t1"))
}

func countOf(calls []string, want string) int {
	n := 0
	for _, c := range calls {
		if c == want {
			n++
		}
	}
	return n
}

// After a runner restart the running turn has no owner we know: a
// session's message is not steered into it (failed, back to the queue),
// and once the turn ended it gets its own turn and its own answer.
func TestCodex_RestartedRunnerDoesNotJoinUnknownTurn(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t-busy": "idle"})
	fc.hold = true
	h1 := newReplyHub(t, []Leased{{ID: "m1", SessionID: "codex-t-busy", Text: "from A", FromSession: "A"}})
	r1 := relayFor(t, h1, sock)
	require.NoError(t, r1.Once(context.Background()))

	// A new runner process: no watches, same daemon, A's turn still runs.
	h2 := newReplyHub(t, []Leased{{ID: "m2", SessionID: "codex-t-busy", Text: "from C", FromSession: "C"}})
	r2 := relayFor(t, h2, sock)
	require.NoError(t, r2.Once(context.Background()))
	h2.mu.Lock()
	assert.Equal(t, []Result{{"m2", Failed}}, h2.settled)
	h2.mu.Unlock()
	fc.mu.Lock()
	require.Len(t, fc.texts, 1, "C was not written into A's turn")
	assert.Contains(t, fc.texts[0], "from A")
	fc.mu.Unlock()

	fc.finish("t-busy", "answer for A")
	require.Eventually(t, func() bool {
		h1.mu.Lock()
		defer h1.mu.Unlock()
		return h1.replies["m1"] != ""
	}, 3*time.Second, 20*time.Millisecond)

	h2.mu.Lock()
	h2.msgs = []Leased{{ID: "m2", SessionID: "codex-t-busy", Text: "from C", FromSession: "C"}}
	h2.mu.Unlock()
	require.NoError(t, r2.Once(context.Background()))
	fc.finish("t-busy", "answer for C")
	require.Eventually(t, func() bool {
		h2.mu.Lock()
		defer h2.mu.Unlock()
		return h2.replies["m2"] != ""
	}, 3*time.Second, 20*time.Millisecond)
	h1.mu.Lock()
	assert.Equal(t, "answer for A", h1.replies["m1"])
	h1.mu.Unlock()
	h2.mu.Lock()
	assert.Equal(t, "answer for C", h2.replies["m2"])
	h2.mu.Unlock()
}
