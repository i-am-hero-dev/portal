package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
)

func TestJobLog(t *testing.T) {
	b64, key := testKey(t)
	var asked map[string]any
	base := fakeGitHub(t, key, &asked)
	t.Cleanup(base.Close)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"), "the token stays at GitHub")
		_, werr := w.Write([]byte("a log"))
		assert.NoError(t, werr)
	}))
	t.Cleanup(files.Close)
	status := http.StatusFound
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/portal/actions/jobs/7/logs" {
			base.Config.Handler.ServeHTTP(w, r)
			return
		}
		assert.NotEmpty(t, r.Header.Get("Authorization"))
		// another host than the 127.0.0.1 of srv
		w.Header().Set("Location", strings.Replace(files.URL, "127.0.0.1", "localhost", 1)+"/signed")
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	api, ctx, project := ReleaseAPI{App: c}, context.Background(), bson.NewObjectID()

	body, err := api.JobLog(ctx, "alice", project, "acme/portal", 7)
	require.NoError(t, err)
	raw, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	assert.Equal(t, "a log", string(raw))
	assert.Equal(t, map[string]any{"actions": "read"}, asked["permissions"])

	for code, gone := range map[int]bool{http.StatusNotFound: false, http.StatusGone: true, http.StatusForbidden: true, http.StatusBadGateway: false} {
		status = code
		_, err = api.JobLog(ctx, "alice", project, "acme/portal", 7) //nolint:bodyclose // there is none with an error
		require.Error(t, err)
		assert.Equal(t, gone, errors.Is(err, release.ErrNoLog), "%d", code)
	}
	status = http.StatusFound
	files.Close()
	_, err = api.JobLog(ctx, "alice", project, "acme/portal", 7) //nolint:bodyclose // there is none with an error
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "signed", "the address is a secret")
	_, err = api.JobLog(ctx, "bob", project, "acme/portal", 7) //nolint:bodyclose // there is none with an error
	require.ErrorIs(t, err, release.ErrNoLog)
	_, err = api.JobLog(ctx, "alice", project, "acme/../portal", 7) //nolint:bodyclose // there is none with an error
	require.ErrorContains(t, err, "bad repo")
}
