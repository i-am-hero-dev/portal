package sessionrelay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePi plays the iamhero Pi extension: <pid>.json plus a socket that
// acks each message and then sends a reply (or refuses, or hangs up).
type fakePi struct {
	mu   sync.Mutex
	got  []string
	how  []string // deliverAs per frame
	sid  string
	seen map[string]bool
	mode string // "ok", "refuse", "drop", "otherreply"
}

func newFakePi(t *testing.T, dir string, pid int, sid string, busy bool, mode string) *fakePi {
	t.Helper()
	f := &fakePi{mode: mode, sid: sid, seen: map[string]bool{}}
	sock := filepath.Join(dir, strconv.Itoa(pid)+".sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	b, err := json.Marshal(map[string]any{"pid": pid, "sessionId": sid, "cwd": "/w/" + sid, "protocol": 1, "busy": busy})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)+".json"), b, 0o600))
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakePi) serve(c net.Conn) {
	defer c.Close()
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return
	}
	var m struct {
		ID        string `json:"id"`
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
		DeliverAs string `json:"deliverAs"`
	}
	_ = json.Unmarshal(line, &m)
	f.mu.Lock()
	mode := f.mode
	dup := f.seen[m.ID]
	switch {
	case m.SessionID != f.sid:
		mode = "wrongsession"
	case dup:
		mode = "dup"
	default:
		f.seen[m.ID] = true
		f.got = append(f.got, m.Text)
		f.how = append(f.how, m.DeliverAs)
	}
	f.mu.Unlock()
	switch mode {
	case "wrongsession":
		_, _ = c.Write([]byte(`{"ok":false,"error":"session changed"}` + "\n"))
	case "dup":
		_, _ = c.Write([]byte(`{"ok":true,"dup":true}` + "\n"))
	case "otherreply":
		_, _ = c.Write([]byte(`{"ok":true}` + "\n"))
		_, _ = c.Write([]byte(fmt.Sprintf(`{"id":"other","sessionId":%q,"reply":"not yours"}`, f.sid) + "\n"))
	case "refuse":
		_, _ = c.Write([]byte(`{"ok":false,"error":"busy"}` + "\n"))
	case "long":
		_, _ = c.Write([]byte(`{"ok":true}` + "\n"))
		_, _ = c.Write([]byte(fmt.Sprintf(`{"id":%q,"sessionId":%q,"reply":%q}`, m.ID, f.sid, strings.Repeat("a", 6000)) + "\n"))
	case "drop":
		// hang up without a word: Pi may or may not have taken it
	default:
		_, _ = c.Write([]byte(`{"ok":true}` + "\n"))
		_, _ = c.Write([]byte(fmt.Sprintf(`{"id":%q,"sessionId":%q,"reply":"answer to %s"}`, m.ID, f.sid, m.ID) + "\n"))
	}
}

// piEnv makes the extension folder and an allowlist file beside it that
// allows the given folders.
func piEnv(t *testing.T, allow ...string) string {
	t.Helper()
	root := shortDir(t)
	dir := filepath.Join(root, "pi")
	require.NoError(t, os.Mkdir(dir, 0o700))
	for _, a := range allow {
		require.NoError(t, AddPiAllow(filepath.Join(root, PiAllowName), a))
	}
	return dir
}

func piRelay(t *testing.T, hub *fakeHub, dir string) *Relay {
	t.Helper()
	return &Relay{
		Hub: &Hub{BaseURL: hub.srv.URL, Token: "t", HTTP: hub.srv.Client(), Machine: "mac1"},
		Dir: t.TempDir(), RunnerID: "r1", Logf: testLogf(t), Alive: func(int) bool { return true },
		Pi: &PiLink{Dir: dir},
	}
}

// Each Pi session gets its own message with the id marker; Pi's ack makes
// it delivered and read, the run's answer comes back as that session's
// reply. A refusal goes back to the queue, a hang-up is uncertain, a
// session that is gone is failed.
func TestPi_OutcomesAndReplies(t *testing.T) {
	dir := piEnv(t, "/w")
	ok := newFakePi(t, dir, 401, "s-ok", false, "ok")
	newFakePi(t, dir, 402, "s-refuse", true, "refuse")
	newFakePi(t, dir, 403, "s-drop", false, "drop")
	hub := newFakeHub(t, []Leased{
		{ID: "m1", SessionID: "pi-s-ok", Text: "run the tests"},
		{ID: "m2", SessionID: "pi-s-refuse", Text: "x"},
		{ID: "m3", SessionID: "pi-s-drop", Text: "y"},
		{ID: "m4", SessionID: "pi-gone", Text: "z"},
	})
	r := piRelay(t, hub, dir)
	require.NoError(t, r.Once(context.Background()))

	assert.ElementsMatch(t, []string{"pi-s-ok", "pi-s-refuse", "pi-s-drop"}, hub.asked)
	assert.Equal(t, []Result{{"m1", Delivered}, {"m2", Failed}, {"m3", Uncertain}, {"m4", Failed}}, hub.settled)
	require.Eventually(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.replies) == 1 && awaited(r) == 1 // the wait ends just after the reply
	}, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"pi-s-ok: answer to m1"}, hub.replies)
	// The hub forwards an answer to the right sender only by in_reply_to.
	assert.Equal(t, []string{"m1"}, hub.replyTo)
	assert.Equal(t, []string{"m1"}, hub.seen)
	r.mu.Lock()
	defer r.mu.Unlock()
	assert.Contains(t, r.state.Awaited, "m3", "Pi may have taken it: it is asked for the answer later")
	assert.Len(t, r.state.Awaited, 1)
	ok.mu.Lock()
	defer ok.mu.Unlock()
	assert.Equal(t, []string{"run the tests\n\n(hero-msg:m1)"}, ok.got)
	assert.Equal(t, []string{"followUp"}, ok.how)
}

// Pi sessions are announced as "Pi · <folder>", busy ones as working; a
// file whose pid disagrees, a dead pid or a bad session id is skipped.
func TestPi_DiscoverAndAnnounce(t *testing.T) {
	dir := piEnv(t, "/w")
	newFakePi(t, dir, 501, "s-a", true, "ok")
	newFakePi(t, dir, 502, "s-dead", false, "ok")
	newFakePi(t, dir, 503, "bad id!", false, "ok")
	b, err := os.ReadFile(filepath.Join(dir, "501.json"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "504.json"), b, 0o600)) //nolint:gosec // test temp dir

	got := DiscoverPi(dir, func(pid int) bool { return pid != 502 })
	require.Len(t, got, 1)
	assert.Equal(t, "pi-s-a", got[0].SessionID)

	hub := newFakeHub(t, nil)
	r := piRelay(t, hub, dir)
	r.Alive = func(pid int) bool { return pid != 502 }
	require.NoError(t, r.Once(context.Background()))
	assert.Equal(t, []string{"pi-s-a UserPromptSubmit"}, hub.events)
	assert.Equal(t, "mac1", hub.machine)
}
