package github

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reaction"
)

// A report may name a commit of a pull request by its first digits.
func TestCommitFinder_ShortIDs(t *testing.T) {
	full := strings.Repeat("ab", 20)
	b64, _ := testKey(t)
	base := fakeGitHub(t, keyOf(t, b64), &map[string]any{})
	t.Cleanup(base.Close)
	onBranch, onTag, onOther, unread := "1111111"+strings.Repeat("a", 33), "2222222"+strings.Repeat("a", 33), "3333333"+strings.Repeat("a", 33), "4444444"+strings.Repeat("a", 33)
	say := func(w http.ResponseWriter, body string) {
		_, err := w.Write([]byte(body))
		assert.NoError(t, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch at := strings.TrimPrefix(r.URL.Path, "/repos/acme/portal/commits/"); at {
		case r.URL.Path:
			switch strings.TrimPrefix(at, "/repos/acme/portal/git/ref/") {
			case "heads/" + onBranch[:7], "tags/" + onTag[:7], onOther[:7]:
				say(w, `{"object":{"type":"commit"}}`)
				return
			case "heads/" + unread[:7]:
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			base.Config.Handler.ServeHTTP(w, r)
		case full[:8], "dead0000": // a branch of that name
			say(w, `{"sha":"`+full+`"}`)
		case onBranch[:7], onBranch:
			say(w, `{"sha":"`+onBranch+`"}`)
		case onTag[:7]:
			say(w, `{"sha":"`+onTag+`"}`)
		case onOther[:7]:
			say(w, `{"sha":"`+onOther+`"}`)
		case unread[:7]:
			say(w, `{"sha":"`+unread+`"}`)
		case "5025025":
			w.WriteHeader(http.StatusBadGateway)
		default: // unknown, or more than one begins so
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	find := func(tenant, sha string) (string, error) {
		found, ferr := CommitFinder{App: c}.Find(t.Context(), tenant, "acme/portal", sha)
		return found.SHA, ferr
	}
	got, err := find("alice", full[:8])
	require.NoError(t, err)
	assert.Equal(t, full, got)
	_, err = find("alice", "1234567")
	require.ErrorIs(t, err, reaction.ErrNoCommit)
	_, err = find("bob", full[:8])
	require.ErrorIs(t, err, reaction.ErrNoCommit)
	// A ref with the name of the short id points to one commit that begins so. Whether
	// there is another one, GitHub does not say.
	for _, sha := range []string{onBranch, onTag, onOther} {
		got, err = find("alice", sha[:7])
		require.ErrorIs(t, err, reaction.ErrNoCommit, sha)
		assert.Empty(t, got)
	}
	got, err = find("alice", onBranch)
	require.NoError(t, err, "a full id is no name")
	assert.Equal(t, onBranch, got)
	for _, sha := range []string{"dead0000", "5025025", unread[:7], "../../x"} {
		got, err = find("alice", sha)
		require.Error(t, err, sha)
		require.NotErrorIs(t, err, reaction.ErrNoCommit, sha)
		assert.Empty(t, got)
	}
}
