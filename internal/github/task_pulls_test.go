package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/taskpr"
)

// A commit belongs to a pull request when its head is built on it and its base is not,
// whether or not GitHub lists it.
func TestTaskPRs_HoldsAndMade(t *testing.T) {
	head, base, mine, mains, other := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40), strings.Repeat("4", 40), strings.Repeat("5", 40)
	compared := map[string]string{
		mine + "..." + head: "ahead", mine + "..." + base: "diverged",
		mains + "..." + head: "ahead", mains + "..." + base: "ahead",
		other + "..." + head: "diverged", head + "..." + head: "identical", head + "..." + base: "behind",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/repos/acme/portal")
		say := func(status int, body any) {
			w.WriteHeader(status)
			assert.NoError(t, json.NewEncoder(w).Encode(body))
		}
		pair, isCompare := strings.CutPrefix(path, "/compare/")
		sha, isCommit := strings.CutPrefix(path, "/commits/")
		switch {
		case path == "/installation":
			say(200, map[string]any{"id": 42})
		case r.URL.Path == "/app/installations/42/access_tokens":
			say(201, map[string]any{"token": "ghs_x", "expires_at": "2099-01-01T00:00:00Z"})
		case isCompare && compared[pair] != "":
			say(200, map[string]any{"status": compared[pair]})
		case isCommit:
			for _, full := range []string{head, base, mine, mains, other} {
				if strings.HasPrefix(full, sha) {
					say(200, map[string]any{"sha": full, "commit": map[string]any{"committer": map[string]any{"date": "2026-12-01T00:00:00Z"}}})
					return
				}
			}
			say(422, map[string]any{"message": "No commit found"})
		case path == "":
			say(200, map[string]any{"default_branch": "main"})
		case path == "/git/ref/heads/main":
			say(200, map[string]any{"object": map[string]any{"sha": base}})
		case strings.HasPrefix(path, "/git/ref/"): // no other branch or tag
			say(404, map[string]any{"message": "Not Found"})
		case isCompare && strings.HasPrefix(pair, other+"..."+base): // no common commit
			say(404, map[string]any{"message": "Not Found"})
		case path == "/pulls/8":
			say(404, map[string]any{"message": "Not Found"})
		default:
			say(502, map[string]any{"message": path})
		}
	}))
	defer srv.Close()
	b64, _ := testKey(t)
	app, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	app.APIURL = srv.URL
	g, p := TaskPRs{App: app}, &taskpr.Pull{HeadSHA: head, BaseSHA: base}
	for name, tc := range map[string]struct {
		sha  string
		want bool
	}{
		"its own": {mine, true}, "its own, short": {mine[:8], true}, "the head": {head, true},
		"one of the default branch": {mains, false}, "one of another branch": {other, false}, "unknown": {"abcdef1", false},
	} {
		got, herr := g.Holds(t.Context(), "alice", "acme/portal", p, tc.sha)
		require.NoError(t, herr, name)
		assert.Equal(t, tc.want, got, name)
	}
	at, err := g.Made(t.Context(), "alice", "acme/portal", other[:8])
	require.NoError(t, err)
	assert.Equal(t, 2026, at.Year())
	at, err = g.Made(t.Context(), "alice", "acme/portal", "abcdef1")
	require.NoError(t, err)
	assert.True(t, at.IsZero(), "the repo has none")
	open := &taskpr.Pull{Open: true, HeadSHA: head, BaseSHA: other}
	in, err := g.Holds(t.Context(), "alice", "acme/portal", open, mains)
	require.NoError(t, err)
	assert.False(t, in, "it is on the default branch now, whatever base GitHub noted")
	in, err = g.Holds(t.Context(), "alice", "acme/portal", &taskpr.Pull{HeadSHA: base}, other)
	require.NoError(t, err)
	assert.False(t, in, "nothing in common")
	_, err = g.Holds(t.Context(), "alice", "acme/portal", &taskpr.Pull{HeadSHA: mine}, other)
	require.ErrorContains(t, err, "502", "a failed read is no answer")

	gone, err := g.Pull(t.Context(), "alice", "acme/portal", 8)
	require.NoError(t, err, "GitHub said that there is none")
	assert.False(t, gone.Open || gone.Merged)
	_, err = g.Pull(t.Context(), "alice", "acme/portal", 9)
	require.Error(t, err)
}
