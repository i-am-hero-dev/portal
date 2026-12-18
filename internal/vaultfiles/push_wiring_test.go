package vaultfiles

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The push receiver is opt-in: a proxy started without it has no /push
// routes at all, so a read-only vault stays read only.
func TestPush_RoutesExistOnlyWhenTurnedOn(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st := &State{HubURL: "https://hub.example.com", VaultID: "v1", Name: "test", Token: "ihv_test"}
	require.NoError(t, st.Save(statePath))
	st, err := LoadState(statePath)
	require.NoError(t, err)

	cfg := Config{Root: dir, Listen: "127.0.0.1:0", PublicURL: "https://files.example.com", HubURL: st.HubURL, StateFile: statePath}
	off, err := New(cfg, st, "test", zap.NewNop())
	require.NoError(t, err)
	cfg.PushGrants = filepath.Join(dir, "push-grants.json")
	on, err := New(cfg, st, "test", zap.NewNop())
	require.NoError(t, err)

	status := func(p *Proxy) int {
		rec := httptest.NewRecorder()
		p.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/push/manifest", nil))
		return rec.Code
	}
	assert.Equal(t, http.StatusNotFound, status(off))
	assert.Equal(t, http.StatusUnauthorized, status(on), "present, and closed to anyone without a token")
}
