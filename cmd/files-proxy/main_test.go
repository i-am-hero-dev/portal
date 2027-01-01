package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/vaultfiles"
	"iamhero.dev/internal/vaultfiles/push"
	"iamhero.dev/pkg/utc"
)

// fakeHub accepts one enrollment code.
func fakeHub(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.URL.Path != "/api/vaults/enroll" || in.Code != "good" {
			http.Error(w, "unknown code", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"vault_id":"v1","name":"notes","token":"ihv_demo"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEnroll_StateOnlyForAGoodCode(t *testing.T) {
	hub, state := fakeHub(t), filepath.Join(t.TempDir(), "proxy", "state.json")
	require.ErrorContains(t, enroll(nil), "needs the code")
	require.ErrorContains(t, enroll([]string{"bad", "--hub", hub.URL, "--state", state}), "404")
	require.ErrorContains(t, enroll([]string{"good", "--hub", "http://hub.example.com", "--state", state}), "https", "the code never goes out in the open")
	require.NoFileExists(t, state)

	require.NoError(t, enroll([]string{"good", "--hub", hub.URL, "--state", state}))
	info, err := os.Stat(state)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it holds the token")
	first, err := vaultfiles.LoadState(state)
	require.NoError(t, err)

	require.NoError(t, enroll([]string{"good", "--hub", hub.URL, "--state", state}))
	again, err := vaultfiles.LoadState(state)
	require.NoError(t, err)
	assert.Equal(t, first.SessionKey, again.SessionKey, "open viewing sessions outlive a second enrollment")
}

func TestServe_RefusesToStart(t *testing.T) {
	dir := t.TempDir()
	hub, state := fakeHub(t), filepath.Join(dir, "state.json")
	const public = "https://files.example.com"
	require.ErrorContains(t, serve([]string{"--root", dir, "--public", public, "--state", state}, zap.NewNop()), "enroll")
	require.NoError(t, enroll([]string{"good", "--hub", hub.URL, "--state", state}))

	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no folder":                   {[]string{"--public", public}, "root"},
		"folder that is gone":         {[]string{"--root", filepath.Join(dir, "gone"), "--public", public}, "root"},
		"public address over http":    {[]string{"--root", dir, "--public", "http://files.example.com"}, "https"},
		"proxies that are no network": {[]string{"--root", dir, "--public", public, "--trusted-proxies", "everyone"}, "everyone"},
	} {
		require.ErrorContains(t, serve(append(c.args, "--state", state, "--listen", "127.0.0.1:99999"), zap.NewNop()), c.want, name)
	}
}

// The commands of both machines, one after the other: a code pairs once, the
// named folder is mirrored and nothing else, and a revoked grant ends it.
func TestPush_FromGrantToRevoke(t *testing.T) {
	dir := t.TempDir()
	vault, source := filepath.Join(dir, "vault"), filepath.Join(dir, "source")
	for path, text := range map[string]string{"notes/a.md": "# A", "private/b.md": "# B"} {
		full := filepath.Join(source, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(text), 0o600))
	}
	require.NoError(t, os.MkdirAll(vault, 0o755))
	hub, state, pushState := fakeHub(t), filepath.Join(dir, "state.json"), filepath.Join(dir, "push.json")
	t.Setenv("FILES_PUSH_GRANTS", "")
	require.NoError(t, enroll([]string{"good", "--hub", hub.URL, "--state", state}))
	st, err := vaultfiles.LoadState(state)
	require.NoError(t, err)
	proxy, err := vaultfiles.New(vaultfiles.Config{
		Root: vault, Listen: "127.0.0.1:0", PublicURL: "https://files.example.com", HubURL: st.HubURL,
		StateFile: state, PushGrants: grantsFile(state),
	}, st, "test", zap.NewNop())
	require.NoError(t, err)
	host := httptest.NewServer(proxy.Handler())
	t.Cleanup(host.Close)

	require.Error(t, pushGrant([]string{"--as", "../outside", "--state", state}), "a target outside the vault")
	require.NoError(t, pushGrant([]string{"--as", "work", "--state", state}))
	code, err := push.OpenStore(grantsFile(state)).NewCode("work", utc.Now())
	require.NoError(t, err)

	run := []string{"run", "--once", "--dir", source, "--include", "notes", "--state", pushState}
	require.Error(t, pushCmd(run, zap.NewNop()), "not paired yet")
	require.Error(t, pushCmd([]string{"enroll", "bad", "--to", host.URL, "--state", pushState}, zap.NewNop()))
	require.NoFileExists(t, pushState)
	require.NoError(t, pushCmd([]string{"enroll", code, "--to", host.URL, "--state", pushState}, zap.NewNop()))
	require.Error(t, pushCmd([]string{"enroll", code, "--to", host.URL, "--state", filepath.Join(dir, "second.json")}, zap.NewNop()), "a code works once")

	require.NoError(t, pushCmd(run, zap.NewNop()))
	require.FileExists(t, filepath.Join(vault, "work", "notes", "a.md"))
	require.NoDirExists(t, filepath.Join(vault, "work", "private"), "only what --include names")

	require.NoError(t, pushRevoke([]string{"--as", "work", "--state", state}))
	require.NoError(t, os.WriteFile(filepath.Join(source, "notes", "c.md"), []byte("# C"), 0o600))
	require.Error(t, pushCmd(run, zap.NewNop()), "the grant is gone")
	require.NoFileExists(t, filepath.Join(vault, "work", "notes", "c.md"))
	require.FileExists(t, filepath.Join(vault, "work", "notes", "a.md"), "what was mirrored stays")
}

func TestPushCmd_Unknown(t *testing.T) {
	require.ErrorContains(t, pushCmd(nil, zap.NewNop()), "usage")
	require.ErrorContains(t, pushCmd([]string{"banana"}, zap.NewNop()), "banana")
	require.ErrorContains(t, pushCmd([]string{"run", "--once"}, zap.NewNop()), "--dir")
}
