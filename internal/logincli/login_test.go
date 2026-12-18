package logincli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/hookpair/proto"
	"iamhero.dev/internal/logincli"
)

// hub fakes the two public endpoints: the third poll answers with state.
func hub(t *testing.T, final proto.PollResponse, startCode int) *httptest.Server {
	t.Helper()
	var polls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc(proto.PathStart, func(w http.ResponseWriter, r *http.Request) {
		var req proto.StartRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "hook @ mybox", req.Name)
		w.WriteHeader(startCode)
		assert.NoError(t, json.NewEncoder(w).Encode(proto.StartResponse{Code: "ABCD-EFGH", Secret: "sec", URL: "https://hub.test/settings/hook-login", ExpiresIn: 600, Interval: 1})) //nolint:gosec // test stub, not a credential
	})
	mux.HandleFunc(proto.PathPoll, func(w http.ResponseWriter, r *http.Request) {
		var req proto.PollRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "sec", req.Secret)
		if polls.Add(1) < 3 {
			assert.NoError(t, json.NewEncoder(w).Encode(proto.PollResponse{State: proto.StatePending}))
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(final))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func opts(srv *httptest.Server, dir string) logincli.Options {
	return logincli.Options{Hub: srv.URL, Host: "mybox", TokenPath: filepath.Join(dir, "cfg", "iamhero", "hook-token"), Every: time.Millisecond}
}

// The code and the page are printed, the token goes to a 0600 file in a
// 0700 directory and never to the terminal.
func TestLogin_WritesTokenFileAndNeverPrintsIt(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StateApproved, Token: "ihr_secret-Token_1"}, http.StatusCreated)
	o := opts(srv, t.TempDir())
	var out bytes.Buffer
	require.NoError(t, logincli.Login(context.Background(), &out, o))

	assert.Contains(t, out.String(), "ABCD-EFGH")
	assert.Contains(t, out.String(), "https://hub.test/settings/hook-login")
	assert.NotContains(t, out.String(), "ihr_secret", "the token is never printed")

	b, err := os.ReadFile(o.TokenPath)
	require.NoError(t, err)
	assert.Equal(t, "ihr_secret-Token_1\n", string(b))
	st, err := os.Stat(o.TokenPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	dir, err := os.Stat(filepath.Dir(o.TokenPath))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
}

// A looser old file is replaced by a 0600 one, not chmodded in place after
// the new token was written to it.
func TestLogin_ReplacesLooseOldFile(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StateApproved, Token: "ihr_new"}, http.StatusCreated)
	o := opts(srv, t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Dir(o.TokenPath), 0o755))
	require.NoError(t, os.WriteFile(o.TokenPath, []byte("old\n"), 0o644)) //nolint:gosec // a deliberately loose file
	require.NoError(t, logincli.Login(context.Background(), &bytes.Buffer{}, o))
	st, err := os.Stat(o.TokenPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	b, err := os.ReadFile(o.TokenPath)
	require.NoError(t, err)
	assert.Equal(t, "ihr_new\n", string(b))
}

func TestLogin_DeniedWritesNothing(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StateDenied}, http.StatusCreated)
	o := opts(srv, t.TempDir())
	err := logincli.Login(context.Background(), &bytes.Buffer{}, o)
	require.ErrorContains(t, err, "denied")
	_, statErr := os.Stat(o.TokenPath)
	assert.True(t, os.IsNotExist(statErr))
}

// A token with characters that do not belong in a header is not stored.
func TestLogin_RefusesMalformedToken(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StateApproved, Token: "bad token\nX: y"}, http.StatusCreated) //nolint:gosec // malformed on purpose
	o := opts(srv, t.TempDir())
	require.Error(t, logincli.Login(context.Background(), &bytes.Buffer{}, o))
	_, err := os.Stat(o.TokenPath)
	assert.True(t, os.IsNotExist(err))
}

func TestLogin_HubErrorsAndURLs(t *testing.T) {
	srv := hub(t, proto.PollResponse{}, http.StatusTooManyRequests)
	err := logincli.Login(context.Background(), &bytes.Buffer{}, opts(srv, t.TempDir()))
	require.ErrorContains(t, err, "429")

	_, err = logincli.CheckHubURL("http://example.com")
	require.Error(t, err, "plain http only for localhost")
	got, err := logincli.CheckHubURL("https://iamhero.dev/x?y")
	require.NoError(t, err)
	assert.Equal(t, "https://iamhero.dev", got)
	_, err = logincli.CheckHubURL("http://127.0.0.1:3000")
	require.NoError(t, err)
}

func TestLogin_StopsWithTheContext(t *testing.T) {
	srv := hub(t, proto.PollResponse{State: proto.StatePending}, http.StatusCreated)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	o := opts(srv, t.TempDir())
	o.Every = 20 * time.Millisecond
	err := logincli.Login(ctx, &bytes.Buffer{}, o)
	require.Error(t, err)
}
