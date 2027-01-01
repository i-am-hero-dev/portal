package runnercli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
)

// Capture the environment at the last boundary before the keeper starts.
func TestKeeperMarksRunnerHostedSession(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"state":"running"}`))
	}))
	defer server.Close()
	run := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 1}
	id := client.NewSessionID()
	var env []string
	stop := errors.New("captured launch")
	kp := &transport.Keeper{Dir: t.TempDir(), KeeperArgv: []string{"keeper"}}
	kp.Launcher = func(_ context.Context, spec transport.KeeperLaunch) (transport.StartedKeeper, error) {
		env = spec.Env
		return transport.StartedKeeper{}, stop
	}
	home, lock := t.TempDir(), t.TempDir()
	h, err := NewClient(server.URL, "paired").OpenKeeperHost(ctx, t.TempDir(), func(context.Context, string, string) (client.SessionConfig, error) {
		return client.SessionConfig{Config: client.Config{WorkDir: home, Env: []string{"EXAMPLE=value"}}, LockDir: lock, Keeper: kp}, nil
	}, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, h.Shutdown(ctx)) }()
	_, err = h.Create(KeeperSpec(run, id))
	require.NoError(t, err)
	require.Error(t, h.Send(ctx, id, "test turn"))
	require.True(t, slices.Contains(env, "IAMHERO_RUNNER_SESSION_ID="+id))
	require.True(t, slices.Contains(env, "EXAMPLE=value"))
}
