package vaultfiles

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// fakeHub answers heartbeat and usage like the hub; up=false makes it fail.
type fakeHub struct {
	mu     sync.Mutex
	up     bool
	keys   map[string]string
	beats  int
	uses   []Use
	useErr bool
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.up || r.Header.Get("X-Vault-Token") != "ihv_test" {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	switch r.URL.Path {
	case "/api/vaults/heartbeat":
		h.beats++
		_ = json.NewEncoder(w).Encode(beatOut{VaultID: "v1", Keys: h.keys}) //nolint:errcheck // test server
	case "/api/vaults/usage":
		if h.useErr {
			http.Error(w, "busy", http.StatusConflict)
			return
		}
		var in struct{ Uses []Use }
		_ = json.NewDecoder(r.Body).Decode(&in) //nolint:errcheck // test server
		h.uses = append(h.uses, in.Uses...)
		_, _ = w.Write([]byte(`{"recorded":1}`)) //nolint:errcheck // test server
	}
}

func newProxy(t *testing.T, hubURL string) (p *Proxy, statePath string) {
	t.Helper()
	dir := t.TempDir()
	statePath = filepath.Join(dir, "state.json")
	st := &State{HubURL: hubURL, VaultID: "v1", Name: "test", Token: "ihv_test"}
	require.NoError(t, st.Save(statePath))
	st, err := LoadState(statePath)
	require.NoError(t, err)
	cfg := Config{Root: dir, Listen: "127.0.0.1:0", PublicURL: "https://files.example.com", HubURL: hubURL, StateFile: statePath}
	p, err = New(cfg, st, "0.2.0+test", zap.NewNop())
	require.NoError(t, err)
	return p, statePath
}

func TestBeat_KeysSavedUsesSentAndRequeued(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	hub := &fakeHub{up: true, keys: map[string]string{"k1": base64.StdEncoding.EncodeToString(pub)}}
	srv := httptest.NewServer(hub)
	defer srv.Close()
	p, statePath := newProxy(t, srv.URL)

	require.True(t, p.CheckIn(context.Background()))
	assert.Len(t, p.srv.keys.get(), 1, "keys from the reply are used")
	saved, err := LoadState(statePath)
	require.NoError(t, err)
	assert.Equal(t, hub.keys, saved.Keys, "and saved for the next start")

	p.srv.usage.add(&Use{JTI: "j1", Status: 302})
	hub.useErr = true
	require.True(t, p.CheckIn(context.Background()), "a failed usage report is not a failed heartbeat")
	assert.Len(t, p.srv.usage.take(100), 1, "uses are put back")
	p.srv.usage.add(&Use{JTI: "j1", Status: 302})
	hub.useErr = false
	require.True(t, p.CheckIn(context.Background()))
	assert.Len(t, hub.uses, 1)

	hub.up = false
	assert.False(t, p.CheckIn(context.Background()), "hub down")
	assert.Len(t, p.srv.keys.get(), 1, "keeps serving with the last keys")
}

func TestUsageQueue_CountsDropped(t *testing.T) {
	q := &usageQueue{}
	for range maxQueued + 3 {
		q.add(&Use{JTI: "x"})
	}
	assert.Equal(t, 3, q.droppedSince())
	assert.Equal(t, 0, q.droppedSince(), "reset after reading")
	q.requeue(make([]Use, 5))
	assert.Equal(t, 5, q.droppedSince(), "requeue past the cap counts too")
}

func TestNextWait_BacksOffWithJitter(t *testing.T) {
	assert.Equal(t, beatEvery, nextWait(0, 0.5))
	assert.Equal(t, 4*beatEvery, nextWait(2, 0.5))
	assert.Equal(t, maxBeatWait, nextWait(30, 0.5), "capped")
	assert.Less(t, nextWait(0, 0), beatEvery)
	assert.Greater(t, nextWait(0, 1), beatEvery)
}

func TestRun_StopsCleanlyAndWaitsForTheBeat(t *testing.T) {
	hub := &fakeHub{up: true}
	srv := httptest.NewServer(hub)
	defer srv.Close()
	p, _ := newProxy(t, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	require.Eventually(t, func() bool { hub.mu.Lock(); defer hub.mu.Unlock(); return hub.beats > 0 }, 30*time.Second, 20*time.Millisecond)
	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err, "a stop is not an error")
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return")
	}
}

func TestLoadState_BrokenFiles(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadState(filepath.Join(dir, "missing.json"))
	require.ErrorContains(t, err, "enroll")
	bad := filepath.Join(dir, "bad.json")
	require.NoError(t, os.WriteFile(bad, []byte("{"), 0o600))
	_, err = LoadState(bad)
	require.Error(t, err)
	empty := filepath.Join(dir, "empty.json")
	require.NoError(t, os.WriteFile(empty, []byte(`{"vault_id":"v1"}`), 0o600))
	_, err = LoadState(empty)
	require.True(t, err != nil && strings.Contains(err.Error(), "incomplete"))
}
