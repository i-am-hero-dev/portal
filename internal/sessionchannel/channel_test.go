package sessionchannel

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRun_HandshakeThenPushesHubMessages drives the channel the way Claude
// Code does: initialize, initialized, then waits for a pushed event that
// comes from the (fake) hub, polled with via=channel and the hook token.
func TestRun_HandshakeThenPushesHubMessages(t *testing.T) {
	var calls atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tok_1", r.Header.Get("Authorization"))
		assert.Equal(t, "sess-1", r.URL.Query().Get("session_id"))
		assert.Equal(t, "channel", r.URL.Query().Get("via"))
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"count":1,"context":"the owner says: wake up"}`)
			return
		}
		_, _ = io.WriteString(w, `{"count":0}`)
	}))
	defer hub.Close()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	env := Env{SessionID: "sess-1", Token: "tok_1", BaseURL: hub.URL}
	go func() { _ = Run(ctx, inR, outW, io.Discard, &env, nil, "test") }()

	lines := bufio.NewScanner(outR)
	send := func(s string) { _, err := io.WriteString(inW, s+"\n"); require.NoError(t, err) }
	next := func() map[string]any {
		require.True(t, lines.Scan())
		var m map[string]any
		require.NoError(t, json.Unmarshal(lines.Bytes(), &m))
		return m
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	init := next()
	res := init["result"].(map[string]any)
	assert.Equal(t, "2025-06-18", res["protocolVersion"])
	caps := res["capabilities"].(map[string]any)["experimental"].(map[string]any)
	assert.Contains(t, caps, "claude/channel")
	assert.Contains(t, res["instructions"], "not from the person at this terminal")

	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	ev := next()
	assert.Equal(t, "notifications/claude/channel", ev["method"])
	assert.Equal(t, "the owner says: wake up", ev["params"].(map[string]any)["content"])

	send(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	assert.Equal(t, float64(2), next()["id"])
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	assert.Contains(t, next(), "error", "unknown methods get an error, not silence")
}

func TestLoadEnv(t *testing.T) {
	_, err0 := LoadEnv(func(k string) string {
		return map[string]string{"CLAUDE_CODE_SESSION_ID": "s1", "IAMHERO_HOOK_TOKEN": "tok"}[k]
	}, t.TempDir())
	require.ErrorIs(t, err0, ErrNotEnabled, "no flag, no polling: the hook must keep the messages")

	env := map[string]string{"IAMHERO_CHANNEL": "1", "CLAUDE_CODE_SESSION_ID": "s1", "IAMHERO_HOOK_TOKEN": "tok"}
	e, err := LoadEnv(func(k string) string { return env[k] }, t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, "https://iamhero.dev", e.BaseURL)

	env["IAMHERO_URL"] = "http://evil.example"
	_, err = LoadEnv(func(k string) string { return env[k] }, t.TempDir())
	assert.Error(t, err, "plain http only for localhost")

	_, err = LoadEnv(func(k string) string { return map[string]string{"IAMHERO_CHANNEL": "1"}[k] }, t.TempDir())
	assert.ErrorContains(t, err, "CLAUDE_CODE_SESSION_ID")

	env = map[string]string{"IAMHERO_CHANNEL": "1", "CLAUDE_CODE_SESSION_ID": "s1", "IAMHERO_HOOK_TOKEN": "bad token\"x"}
	_, err = LoadEnv(func(k string) string { return env[k] }, t.TempDir())
	assert.True(t, err != nil && strings.Contains(err.Error(), "hook token"))
}

// After /clear the hook writes the new session id; the next poll uses it.
func TestPoller_FollowsSessionFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "claude-1.session")
	p := &Poller{SessionID: "start", SessionFile: f}
	assert.Equal(t, "start", p.current(), "no file yet")
	require.NoError(t, os.WriteFile(f, []byte("after-clear\n"), 0o600))
	assert.Equal(t, "after-clear", p.current())
	require.NoError(t, os.WriteFile(f, []byte("bad id; rm -rf"), 0o600))
	assert.Equal(t, "start", p.current(), "junk in the file is ignored")
}

// When Claude Code closes stdin, Run returns and the reply socket is gone
// at once (the process exits right after, no time for goroutines).
func TestRun_SocketModeRemovesReplySocketOnExit(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ihr")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	peer := filepath.Join(dir, "1.sock")
	sessFile := filepath.Join(dir, "1.json")
	require.NoError(t, os.WriteFile(sessFile, []byte(`{"peerProtocol":1}`), 0o600))
	env := &Env{
		SessionID: "s1", Token: "t", BaseURL: "http://127.0.0.1:1", Mode: ModeSocket,
		Socket: SocketTarget{Path: peer, Token: "x", SessionFile: sessFile},
	}

	inR, inW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Run(context.Background(), inR, io.Discard, io.Discard, env, nil, "test") }()
	_, err = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`+"\n"+`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	require.NoError(t, err)
	path := listenPath(peer)
	require.Eventually(t, func() bool { _, serr := os.Stat(path); return serr == nil }, 15*time.Second, 10*time.Millisecond)

	require.NoError(t, inW.Close())
	require.NoError(t, <-done)
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err), "reply socket removed when Run returns")
}
