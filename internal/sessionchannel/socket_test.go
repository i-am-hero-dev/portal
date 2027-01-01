package sessionchannel

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeSession writes a fake ~/.claude/sessions/<pid>.json.
func writeSession(t *testing.T, home string, pid, protocol int, sock string) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "sessions")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	p := filepath.Join(dir, strconv.Itoa(pid)+".json")
	b, err := json.Marshal(map[string]any{"pid": pid, "peerProtocol": protocol, "messagingSocketPath": sock})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, b, 0o600))
	return p
}

// listen opens a unix socket that collects the lines of each connection.
func listen(t *testing.T) (path string, got <-chan []string) {
	t.Helper()
	// Short path: unix socket paths are limited to ~104 bytes on macOS.
	dir, err := os.MkdirTemp("/tmp", "ihs")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path = filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	lines := make(chan []string, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			var read []string
			sc := bufio.NewScanner(c)
			sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
			for sc.Scan() {
				read = append(read, sc.Text())
			}
			_ = c.Close()
			lines <- read
		}
	}()
	return path, lines
}

func TestLoadEnv_SocketModeFromEnv(t *testing.T) {
	env := map[string]string{
		"IAMHERO_CHANNEL": "socket", "CLAUDE_CODE_SESSION_ID": "s1", "IAMHERO_HOOK_TOKEN": "tok",
		"CLAUDE_CODE_MESSAGING_SOCKET": "/tmp/cc-socks/1.sock", "CLAUDE_CODE_MESSAGING_TOKEN": "abc123",
	}
	e, err := LoadEnv(func(k string) string { return env[k] }, t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, ModeSocket, e.Mode)
	assert.Equal(t, "/tmp/cc-socks/1.sock", e.Socket.Path)
	assert.Equal(t, "abc123", e.Socket.Token)
}

func TestLoadEnv_StdioAliases(t *testing.T) {
	for _, v := range []string{"1", "stdio"} {
		env := map[string]string{"IAMHERO_CHANNEL": v, "CLAUDE_CODE_SESSION_ID": "s1", "IAMHERO_HOOK_TOKEN": "tok"}
		e, err := LoadEnv(func(k string) string { return env[k] }, t.TempDir())
		require.NoError(t, err)
		assert.Equal(t, ModeStdio, e.Mode, v)
	}
}

// Older Claude Code passes no messaging env: the session file of our
// parent and its key file name the socket and the token.
func TestLoadSocketTarget_FallbackToSessionFiles(t *testing.T) {
	home := t.TempDir()
	sock := "/tmp/cc-socks/4242.sock"
	writeSession(t, home, 4242, 1, sock)
	sum := sha256.Sum256([]byte(sock))
	key := filepath.Join(home, ".claude", "sessions", fmt.Sprintf("4242.%s.key", hex.EncodeToString(sum[:])))
	require.NoError(t, os.WriteFile(key, []byte(`{"peerToken":"peer_tok","pidDomain":"darwin"}`), 0o600))

	tgt, err := loadSocketTarget(func(string) string { return "" }, home, 4242)
	require.NoError(t, err)
	assert.Equal(t, sock, tgt.Path)
	assert.Equal(t, "peer_tok", tgt.Token)

	_, err = loadSocketTarget(func(string) string { return "" }, t.TempDir(), 4242)
	require.Error(t, err, "no env and no session file: nothing to deliver to")
}

func TestSocketTarget_PushWritesAuthThenMessage(t *testing.T) {
	path, got := listen(t)
	tgt := SocketTarget{Path: path, Token: "tok123"}
	require.NoError(t, tgt.Push("the owner says: <b>hi</b>"))

	lines := <-got
	require.Len(t, lines, 2)
	assert.JSONEq(t, `{"type":"auth","token":"tok123"}`, lines[0])
	var f struct {
		MsgV    int    `json:"msgV"`
		Type    string `json:"type"`
		From    string `json:"from"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &f))
	assert.Equal(t, 1, f.MsgV)
	assert.Equal(t, "user", f.Message.Role)
	assert.Contains(t, f.Message.Content, `from-name="iamhero"`)
	assert.Contains(t, f.Message.Content, "the owner says: <b>hi</b>")
	assert.NotContains(t, f.Message.Content, "from-mode", "we never claim the sender's permission mode")
}

// An unknown protocol version: nothing is written to the socket and the
// hub is not polled, so the message stays queued.
func TestRun_SocketUnknownProtocolDoesNotPollOrWrite(t *testing.T) {
	var polls atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		polls.Add(1)
		_, _ = io.WriteString(w, `{"count":1,"context":"hello"}`)
	}))
	defer hub.Close()
	home := t.TempDir()
	path, got := listen(t)
	sessFile := writeSession(t, home, 7, 2, path)

	var logs safeBuf
	p := &Poller{BaseURL: hub.URL, Token: "tok", SessionID: "s1", HTTP: hub.Client(), Every: 10 * time.Millisecond}
	tgt := SocketTarget{Path: path, Token: "t", SessionFile: sessFile}
	p.Gate = tgt.Check
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	p.Run(ctx, socketPush(tgt, logs.logf), logs.logf)

	assert.Zero(t, polls.Load(), "the hub must not be polled")
	select {
	case l := <-got:
		t.Fatalf("socket got %v", l)
	default:
	}
	assert.Contains(t, logs.String(), "messaging protocol 2")

	// Same setup with protocol 1 delivers.
	writeSession(t, home, 7, 1, path)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel2()
	go p.Run(ctx2, socketPush(tgt, logs.logf), logs.logf)
	select {
	case l := <-got:
		require.Len(t, l, 2)
		assert.Contains(t, l[1], "hello")
	case <-ctx2.Done():
		t.Fatal("protocol 1: message not delivered")
	}
}

// safeBuf collects log lines from the poller goroutine.
type safeBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *safeBuf) logf(f string, a ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(&s.b, f+"\n", a...)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
