package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestStartTwice(t *testing.T) {
	late := fmt.Errorf("%w: %w", errNotAttached, context.DeadlineExceeded)
	for name, c := range map[string]struct {
		errs  []error
		tries int
	}{
		"it started":                    {[]error{nil}, 1},
		"not ready the first time":      {[]error{late, nil}, 2},
		"never ready":                   {[]error{late, late, nil}, 2},
		"the first message was sent":    {[]error{fmt.Errorf("send Codex first turn: %w", context.DeadlineExceeded), nil}, 1},
		"what it left is not removed":   {[]error{errors.Join(late, errNotRolledBack), nil}, 1},
		"stopped while it was starting": {[]error{errors.Join(late, errStoppedEarly), nil}, 1},
	} {
		tries := 0
		err := (&Loop{Log: zap.NewNop()}).startTwice(t.Context(), &proto.Run{ID: runA}, func() error {
			tries++
			return c.errs[tries-1]
		})
		assert.Equal(t, c.tries, tries, name)
		assert.Equal(t, c.errs[tries-1], err, name)
	}
}

// A Codex server that takes the connection and hangs up: the session is tried twice and
// the run then ends with the reason.
func TestCreateCodex_ASessionThatIsNotReadyIsStartedAgain(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("/tmp", "ihs-") // the path of a socket has to be short
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	base := filepath.Join(dir, "codex")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "home"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "instance-1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "current"), []byte("instance-1"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(base, "instance-1", filesRaised), nil, 0o600))
	sock, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(base, "instance-1", "rpc"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sock.Close() })
	var asked atomic.Int32
	go func() {
		for {
			conn, aerr := sock.Accept()
			if aerr != nil {
				return
			}
			go func() {
				if n, _ := conn.Read(make([]byte, 1)); n > 0 { // the look whether it is there sends nothing
					asked.Add(1)
				}
				_ = conn.Close()
			}()
		}
	}()
	var sessions atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		var rep proto.Report
		if json.NewDecoder(q.Body).Decode(&rep) == nil && rep.State == model.RunRunning {
			assert.DirExists(t, filepath.Join(dir, "runs", runA, "acme__shop", ".git"), "the first try left no clone to the second")
			sessions.Add(1)
		}
		assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunRunning}))
	}))
	t.Cleanup(hub.Close)

	client := NewClient(hub.URL, "test")
	cfg := &Config{DataDir: dir, CodexSessions: true, Repos: map[string]string{"acme/shop": gitRepo(t)}}
	pool := &keeperPool{}
	_, release := openKeeperPool(t.Context(), client, cfg, zap.NewNop(), pool)
	t.Cleanup(release)
	l := &Loop{Hub: client, Cfg: cfg, Log: zap.NewNop(), Beat: time.Minute, HubURL: hub.URL, keepers: pool}
	r := &proto.Run{ID: runA, LeaseEpoch: 1, Pipeline: model.CodexPipeline, TaskKey: "DEMO-1", Title: "test", MCPToken: "t", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-2"}}
	err = l.createCodex(proto.WithLeaseEpoch(t.Context(), 1), r)
	require.ErrorIs(t, err, errNotAttached)
	require.NotErrorIs(t, err, errNotRolledBack)
	assert.Equal(t, int32(2), sessions.Load(), "a new session each time")
	assert.Equal(t, int32(2), asked.Load())
}
