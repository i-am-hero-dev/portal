package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A restarted runner goes on with the orchestrator's session. One refused as stale does not open
// it and leaves its record as it is.
func TestKeeperHostRestartKeepsTheOrchestratorSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	run := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 3, Stay: true}
	const session = "6b5da251-f89b-40a2-8fc4-20efe29149fd"
	var stale atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "3", r.Header.Get(proto.LeaseHeader))
		if stale.Load() {
			w.Header().Set(proto.LeaseHeader, "stale")
			w.WriteHeader(http.StatusConflict)
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunWaiting}))
	}))
	defer server.Close()
	hub := NewClient(server.URL, "paired")
	runtime := func(context.Context, string, string) (client.SessionConfig, error) {
		return client.SessionConfig{
			LockDir: filepath.Join(dir, "locks"),
			Keeper:  &transport.Keeper{Dir: filepath.Join(dir, "keeper"), Tracker: "claude"},
		}, nil
	}
	h, err := hub.OpenKeeperHost(ctx, dir, runtime, nil)
	require.NoError(t, err)
	_, err = h.Create(KeeperSpec(run, session))
	require.NoError(t, err)
	require.NoError(t, h.Shutdown(ctx))
	record := filepath.Join(dir, "keeper-registry", session+".json")
	before, err := os.ReadFile(record)
	require.NoError(t, err)

	restart := func() (sessions []string, errs []error) {
		h, err := hub.OpenKeeperHost(ctx, dir, runtime, nil)
		require.NoError(t, err)
		for _, s := range h.List() {
			sessions = append(sessions, s.Spec.ID)
		}
		errs = h.LoadErrors()
		require.NoError(t, h.Shutdown(ctx))
		return sessions, errs
	}
	sessions, errs := restart()
	assert.Empty(t, errs)
	assert.Equal(t, []string{session}, sessions)

	stale.Store(true)
	sessions, errs = restart()
	require.Len(t, errs, 1)
	require.ErrorIs(t, errs[0], ErrStaleEpoch)
	assert.Empty(t, sessions, "a fenced keeper is not opened")
	after, err := os.ReadFile(record)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
