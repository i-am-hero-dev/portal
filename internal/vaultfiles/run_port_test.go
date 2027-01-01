package vaultfiles

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// An address that is taken ends the proxy with an error, so launchd or
// systemd sees it: a process that only sends heartbeats serves nobody.
func TestRun_AddressInUse(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed below
	require.NoError(t, err)
	defer func() { _ = busy.Close() }()

	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st := &State{HubURL: "http://127.0.0.1:1", VaultID: "v1", Name: "test", Token: "ihv_test"}
	require.NoError(t, st.Save(statePath))
	p, err := New(Config{Root: dir, Listen: busy.Addr().String(), PublicURL: "https://files.example.com", HubURL: st.HubURL, StateFile: statePath}, st, "test", zap.NewNop())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	select {
	case err := <-done:
		require.ErrorContains(t, err, "address already in use")
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return")
	}
}
