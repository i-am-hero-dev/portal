//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The Codex server refuses the first session of a commit review and answers the second,
// which has a clone of its own with the commit it was asked for, and a prompt that names it.
func TestCreateCodex_TheSecondStartHasTheCommit(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ihs-") // the path of a socket has to be short
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	base := filepath.Join(dir, "codex")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "home"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "instance-1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "current"), []byte("instance-1"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(base, "instance-1", filesRaised), nil, 0o600))
	repo := gitRepo(t)
	changeFile(t, repo)
	asked := run(t, repo, "rev-parse", "HEAD")
	run(t, repo, "commit", "-q", "--allow-empty", "-m", "a newer one")
	clone := filepath.Join(dir, "runs", runA, "acme__shop")

	var attached atomic.Int32
	prompt := make(chan string, 1)
	sock, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(base, "instance-1", "rpc"))
	require.NoError(t, err)
	server := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if attached.Add(1) == 1 {
			assert.NoError(t, os.WriteFile(filepath.Join(clone, "left"), nil, 0o600)) // of the first try
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		conn, aerr := websocket.Accept(w, q, nil)
		if assert.NoError(t, aerr) {
			answerCodex(q.Context(), conn, prompt)
		}
	})}
	go func() { _ = server.Serve(sock) }()
	t.Cleanup(func() { _ = server.Close() })
	var sessions []string
	var past []*model.PastPoints
	asks := 0
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasSuffix(q.URL.Path, "/past-points") {
			if asks++; asks > 1 {
				http.Error(w, "away", http.StatusBadGateway)
				return
			}
			assert.NoError(t, json.NewEncoder(w).Encode(proto.PastPointsReply{Points: []string{"DEMO-2: a finding"}, Found: 1}))
			return
		}
		var rep proto.Report
		if json.NewDecoder(q.Body).Decode(&rep) == nil && rep.State == model.RunRunning && rep.Folder != "" {
			sessions, past = append(sessions, rep.SessionID), append(past, rep.Past)
			assert.Equal(t, asked, run(t, clone, "rev-parse", "HEAD"))
			assert.NoFileExists(t, filepath.Join(clone, "left"), "a clone of its own")
		}
		assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunRunning}))
	}))
	t.Cleanup(hub.Close)

	client := NewClient(hub.URL, "test")
	cfg := &Config{DataDir: dir, CodexSessions: true, Repos: map[string]string{"acme/shop": repo}}
	pool := &keeperPool{}
	_, release := openKeeperPool(t.Context(), client, cfg, zap.NewNop(), pool)
	t.Cleanup(release)
	l := &Loop{Hub: client, Cfg: cfg, Log: zap.NewNop(), Beat: time.Minute, HubURL: hub.URL, keepers: pool, again: time.Millisecond}
	r := &proto.Run{ID: runA, LeaseEpoch: 1, Pipeline: model.CodexPipeline, TaskKey: "DEMO-1", Title: "test", MCPToken: "t", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: asked}
	require.NoError(t, l.launchTwice(proto.WithLeaseEpoch(t.Context(), 1), r, l.createCodex))
	assert.Equal(t, int32(2), attached.Load())
	require.Len(t, sessions, 2)
	assert.NotEqual(t, sessions[0], sessions[1])
	assert.Equal(t, []*model.PastPoints{{Found: 1, Given: 1}, {Failed: true}}, past, "the numbers of each start are its own")
	sent := <-prompt
	assert.Contains(t, sent, asked)
	assert.NotContains(t, sent, "DEMO-2")
}

// answerCodex speaks as much of the protocol of Codex as the start of a session needs.
func answerCodex(ctx context.Context, conn *websocket.Conn, prompt chan<- string) {
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage
			Method string
			Params struct{ Input json.RawMessage }
		}
		if json.Unmarshal(raw, &msg) != nil || msg.ID == nil {
			continue
		}
		result := map[string]any{}
		switch msg.Method {
		case "thread/start":
			result["thread"] = map[string]any{"id": "thread-1"}
		case "turn/start":
			prompt <- string(msg.Params.Input)
			result["turn"] = map[string]any{"id": "turn-1", "status": "inProgress"}
		}
		answer, _ := json.Marshal(map[string]any{"id": msg.ID, "result": result})
		if conn.Write(ctx, websocket.MessageText, answer) != nil {
			return
		}
	}
}
