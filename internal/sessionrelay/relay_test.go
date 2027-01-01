package sessionrelay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/sessionchannel"
)

// fakeSession writes <pid>.json and its key file into dir and listens on a
// real unix socket, as Claude Code does.
func fakeSession(t *testing.T, dir, sockDir string, pid int, sid string, protocol int) string {
	t.Helper()
	sock := filepath.Join(sockDir, fmt.Sprintf("%d.sock", pid))
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	b, err := json.Marshal(map[string]any{"pid": pid, "sessionId": sid, "peerProtocol": protocol, "messagingSocketPath": sock})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", pid)), b, 0o600))
	sum := sha256.Sum256([]byte(sock))
	key := filepath.Join(dir, fmt.Sprintf("%d.%s.key", pid, hex.EncodeToString(sum[:])))
	require.NoError(t, os.WriteFile(key, []byte(`{"peerToken":"tok-`+sid+`"}`), 0o600))
	return sock
}

// shortDir: macOS caps unix socket paths near 104 bytes, t.TempDir is long.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "rl")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func TestDiscover_OnlyLiveSessionsWeCanWriteTo(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	fakeSession(t, dir, sock, 101, "s-live", 1)
	fakeSession(t, dir, sock, 102, "s-dead", 1)
	fakeSession(t, dir, sock, 103, "s-proto2", 2)
	fakeSession(t, dir, sock, 104, "s-nokey", 1)
	require.NoError(t, os.Remove(globOne(t, dir, "104.*.key")))
	// A file whose name and content disagree on the pid is ignored.
	b, err := os.ReadFile(filepath.Join(dir, "101.json"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "105.json"), b, 0o600)) //nolint:gosec // test temp dir

	got := Discover(dir, func(pid int) bool { return pid != 102 })
	require.Len(t, got, 1)
	assert.Equal(t, "s-live", got[0].ID)
	assert.Equal(t, "tok-s-live", got[0].Target.Token)
}

func globOne(t *testing.T, dir, pattern string) string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, pattern))
	require.NoError(t, err)
	require.Len(t, m, 1)
	return m[0]
}

// fakeHub serves lease (the given messages, once) and records settles and
// replies.
type fakeHub struct {
	mu       sync.Mutex
	msgs     []Leased
	asked    []string
	settled  []Result
	replies  []string
	replyTo  []string // in_reply_to of each reply ("" when none)
	events   []string
	problems []string // delivery_problem of each event
	seen     []string
	machine  string
	srv      *httptest.Server
	leaseErr bool
	// refuseEnd is the status a SessionEnd gets; 0: it is taken.
	refuseEnd int
	onEnd     func() // runs when a SessionEnd arrives, before it is answered
	refused   int    // how many were refused
	// unrecorded: outcomes do not reach the hub's records.
	unrecorded bool
	endsOfHub
	// onLease runs while the lease request is answered (a session changes
	// behind the relay's back there).
	onLease func()
	// build answers /version; nil: the hub does not know its build.
	build func() string
}

func newFakeHub(t *testing.T, msgs []Leased) *fakeHub {
	h := &fakeHub{msgs: msgs}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var in map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.tellTime(w, r)
		switch r.URL.Path {
		case "/version":
			build := "unknown"
			if h.build != nil {
				build = h.build()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"gitCommit": build}})
		case "/api/v1/agent-messages/lease":
			_ = json.Unmarshal(in["session_ids"], &h.asked)
			if h.onLease != nil {
				h.onLease()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": h.msgs})
			h.msgs = nil
		case "/api/v1/agent-messages/settle":
			var rs []Result
			_ = json.Unmarshal(in["results"], &rs)
			h.settled = append(h.settled, rs...)
			ok := make([]map[string]any, 0, len(rs))
			for _, x := range rs {
				ok = append(ok, map[string]any{"id": x.ID, "ok": !h.unrecorded})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": ok})
		case "/api/v1/agent-messages/reply":
			var sid, text, irt string
			_ = json.Unmarshal(in["session_id"], &sid)
			_ = json.Unmarshal(in["text"], &text)
			_ = json.Unmarshal(in["in_reply_to"], &irt)
			if utf8.RuneCountInString(text) > agentmsg.MaxDirectText { // as the hub does
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			h.replies = append(h.replies, sid+": "+text)
			h.replyTo = append(h.replyTo, irt)
			w.WriteHeader(http.StatusCreated)
		case "/api/v1/agent-events":
			var sid, ev string
			_ = json.Unmarshal(in["session_id"], &sid)
			_ = json.Unmarshal(in["hook_event_name"], &ev)
			if h.onEnd != nil && ev == "SessionEnd" {
				h.onEnd()
			}
			if h.refuseEnd != 0 && ev == "SessionEnd" {
				h.refused++
				w.WriteHeader(h.refuseEnd)
				return
			}
			h.note(sid, ev, in)
			var place map[string]string
			_ = json.Unmarshal(in["_iamhero"], &place)
			h.problems = append(h.problems, place["delivery_problem"])
			h.machine = r.Header.Get("X-Machine")
			h.answerEvent(w, ev)
		case "/api/v1/agent-messages/seen":
			var ids []string
			_ = json.Unmarshal(in["ids"], &ids)
			h.seen = append(h.seen, ids...)
			_, _ = w.Write([]byte(`{"marked":1}`))
		}
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func TestRelay_OutcomesPerMessage(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	fakeSession(t, dir, sock, 201, "a", 1)
	fakeSession(t, dir, sock, 202, "b", 1)
	hub := newFakeHub(t, []Leased{
		{ID: "m1", SessionID: "a", Text: "the owner says: hi"},
		{ID: "m2", SessionID: "b", Text: "for b"},
		{ID: "m3", SessionID: "gone", Text: "nobody"},
		{ID: "m4", SessionID: "a", Text: "breaks"},
	})
	var pushed []string
	r := &Relay{
		Hub: &Hub{BaseURL: hub.srv.URL, Token: "t", HTTP: hub.srv.Client()}, Dir: dir, RunnerID: "r1", Logf: testLogf(t),
		Alive: func(int) bool { return true },
		Push: func(tg sessionchannel.SocketTarget, text string) error {
			pushed = append(pushed, filepath.Base(tg.Path)+"|"+tg.From+"|"+text)
			switch {
			case strings.HasPrefix(text, "for b"):
				return fmt.Errorf("%w: dial: refused", sessionchannel.ErrNotSent)
			case strings.HasPrefix(text, "breaks"):
				return errors.New("write: broken pipe")
			}
			return nil
		},
	}
	require.NoError(t, r.Once(context.Background()))

	assert.ElementsMatch(t, []string{"a", "b"}, hub.asked, "one lease for all live sessions")
	assert.Equal(t, []Result{{"m1", Delivered}, {"m2", Failed}, {"m3", Failed}, {"m4", Uncertain}}, hub.settled)
	require.Len(t, pushed, 3, "no write for a session that is not live")
	assert.Contains(t, pushed[0], "201.sock|uds:"+sock+"/iamhero-relay-", "from is our reply socket")
	assert.True(t, strings.HasSuffix(pushed[0], "the owner says: hi\n\n(hero-msg:m1)"), "the message carries its id")
}

// A session answers with SendMessage on our socket; only a session we
// delivered to is accepted, and the answer is stored for it.
func TestRelay_RepliesRoutedToTheirSession(t *testing.T) {
	dir, sock := t.TempDir(), shortDir(t)
	peer := fakeSession(t, dir, sock, 301, "s1", 1)
	hub := newFakeHub(t, []Leased{{ID: "m1", SessionID: "s1", Text: "hi"}})
	r := &Relay{
		Hub: &Hub{BaseURL: hub.srv.URL, Token: "t", HTTP: hub.srv.Client()}, Dir: dir, RunnerID: "r1", Logf: testLogf(t), Alive: func(int) bool { return true },
		Push: func(sessionchannel.SocketTarget, string) error { return nil },
	}
	pids := fakePeerPIDs(r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, r.Once(ctx))
	r.mu.Lock()
	from := r.from
	r.mu.Unlock()
	require.NotEmpty(t, from)

	send := func(sender, text string) {
		conn, err := net.Dial("unix", strings.TrimPrefix(from, "uds:"))
		require.NoError(t, err)
		pids <- 301
		b, err := json.Marshal(map[string]any{"type": "user", "from": sender, "message": map[string]string{"role": "user", "content": text}})
		require.NoError(t, err)
		_, err = conn.Write(append(b, '\n'))
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	}
	send("uds:/tmp/other.sock", "forged")
	send("uds:"+peer, "<cross-session-message from=\"uds:"+peer+"\">done</cross-session-message>")
	require.Eventually(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.replies) == 1
	}, 8*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"s1: done"}, hub.replies)
	assert.Equal(t, []string{"m1"}, hub.replyTo, "the answer names the message written into the session")
}
