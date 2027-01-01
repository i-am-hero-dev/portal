package github

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommitFinder_Contains(t *testing.T) {
	main, old, gone := strings.Repeat("ab", 20), strings.Repeat("cd", 20), strings.Repeat("ef", 20)
	b64, _ := testKey(t)
	base := fakeGitHub(t, keyOf(t, b64), &map[string]any{})
	t.Cleanup(base.Close)
	answers := map[string]string{
		"":                               `{"default_branch":"main"}`,
		"/git/ref/heads/main":            `{"object":{"sha":"` + main + `"}}`,
		"/compare/" + old + "..." + main: `{"status":"ahead"}`,
		"/compare/" + main + "..." + old: `{"status":"behind"}`,
		"/compare/" + old + "..." + gone: `{"status":"diverged"}`,
		"/compare/" + gone + "..." + old: `{}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at, ours := strings.CutPrefix(r.URL.Path, "/repos/acme/portal")
		if !ours || strings.HasPrefix(at, "/installation") {
			base.Config.Handler.ServeHTTP(w, r)
			return
		}
		body, ok := answers[at]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"message":"Not Found"}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	for name, tc := range map[string]struct {
		head, sha string
		want      bool
	}{
		"an older commit of the default branch": {"", old, true},
		"its last commit":                       {"", main, true},
		"a commit that a force push removed":    {"", gone, false},
		"a newer commit is not in an older one": {old, main, false},
		"commits of two branches":               {gone, old, false},
	} {
		got, cerr := CommitFinder{App: c}.Contains(t.Context(), "alice", "acme/portal", tc.head, tc.sha)
		require.NoError(t, cerr, name)
		assert.Equal(t, tc.want, got, name)
	}
	_, err = CommitFinder{App: c}.Contains(t.Context(), "alice", "acme/portal", old, gone)
	require.Error(t, err, "an answer without a status says nothing")
	_, err = CommitFinder{App: c}.Contains(t.Context(), "alice", "acme/portal", "main", old)
	require.Error(t, err)
}
