package sessionrelay

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/sessionchannel"
	"iamhero.dev/pkg/utc"
)

// oneCutReply: the hub, which refuses a text over its limit, has one reply to
// m1. It starts as the answer does and says that it was cut.
func oneCutReply(t *testing.T, hub *fakeHub, sessionID, starts string) {
	t.Helper()
	require.Eventually(t, func() bool { return replyCount(hub)() > 0 }, 8*time.Second, 10*time.Millisecond, "the answer was lost")
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Len(t, hub.replies, 1)
	assert.Equal(t, []string{"m1"}, hub.replyTo)
	assert.True(t, strings.HasPrefix(hub.replies[0], sessionID+": "+starts), hub.replies[0][:80])
	assert.Contains(t, hub.replies[0], "cut this answer: it has 6000 characters")
}

func TestCodex_LongAnswerIsCut(t *testing.T) {
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	fc.hold = true
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "codex-t1", Text: "review it", FromSession: "sA"}})
	r := codexRelay(t, hub, sock, true)
	require.NoError(t, r.Once(context.Background()))
	fc.finish("t1", "Verdict: ok. "+strings.Repeat("ї", 6000-13))
	oneCutReply(t, hub, "codex-t1", "Verdict: ok. ї")
}

func TestPi_LongAnswerIsCut(t *testing.T) {
	dir := piEnv(t, "/w")
	newFakePi(t, dir, 401, "s1", false, "long")
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "pi-s1", Text: "review it"}})
	require.NoError(t, piRelay(t, hub, dir).Once(context.Background()))
	oneCutReply(t, hub, "pi-s1", "aaa")
}

// Claude quotes the id of the message at the end, in the part that is cut.
func TestRelay_LongClaudeAnswerIsCutAndKeepsItsMessage(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 403, "sB", 1)
	a, c := strings.Repeat("a", 24), strings.Repeat("c", 24)
	hub := newFakeHub(t, []Leased{
		{ID: a, SessionID: "sB", Text: "q from A", FromSession: "sA"},
		{ID: c, SessionID: "sB", Text: "q from C", FromSession: "sC"},
	})
	r := newReplyRelay(t, hub, dir)
	pids := fakePeerPIDs(r)
	require.NoError(t, r.Once(context.Background()))
	sendFrame(t, r, pids, 403, peer, strings.Repeat("x", 6000)+" (hero-msg:"+a+")")
	require.Eventually(t, func() bool { return replyCount(hub)() == 1 }, 8*time.Second, 10*time.Millisecond, "the answer was lost")
	assert.Equal(t, []string{a}, hub.replyTo)
	assert.Contains(t, hub.replies[0], "cut this answer")
}

// A runner from before the cut left the whole text in the outbox.
func TestOutbox_LongAnswerOfAnEarlierRunnerIsCut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.jsonl")
	line, err := json.Marshal(outboxEntry{ReplyID: "reply-m1", SessionID: "s1", InReplyTo: "m1", Text: strings.Repeat("a", 6000), Created: utc.Now()})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, append(line, '\n'), 0o600))
	hub := newFakeHub(t, nil)
	r := newReplyRelay(t, hub, t.TempDir())
	r.OutboxPath = path
	r.flushOutbox(context.Background())
	oneCutReply(t, hub, "s1", "aaa")
	assert.Empty(t, r.box().snapshot())
}

// The cut text is what waits in the outbox: a line of over 1 MB would hide
// every answer after it from the next runner.
func TestOutbox_HugeAnswerDoesNotHideTheNext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.jsonl")
	r := outboxRelay(newOutboxHub(t, func(int) string { return "503" }), path, t)
	require.NoError(t, r.sendReply(context.Background(), "s1", strings.Repeat("a", 2<<20), "m1"))
	require.NoError(t, r.sendReply(context.Background(), "s1", "short", "m2"))
	left := readOutbox(path)
	require.Len(t, left, 2)
	assert.LessOrEqual(t, len(left[0].Text), agentmsg.MaxDirectText)
	assert.Equal(t, sessionchannel.FitReply(left[0].Text), left[0].Text)
}
