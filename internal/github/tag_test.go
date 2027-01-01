package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
)

func TestTagRelease(t *testing.T) {
	b64, key := testKey(t)
	var asked, sent map[string]any
	base := fakeGitHub(t, key, &asked)
	t.Cleanup(base.Close)
	const tag = "refs/tags/release/" + productionSHA
	var calls []string
	created, body, removed, left := http.StatusCreated, `{}`, http.StatusNoContent, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /repos/acme/portal/git/refs":
			calls = append(calls, "create")
			assert.Equal(t, "token ghs_x", r.Header.Get("Authorization"))
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			w.WriteHeader(created)
			_, _ = w.Write([]byte(body))
		case "DELETE /repos/acme/portal/git/" + tag:
			calls = append(calls, "remove")
			w.WriteHeader(removed)
			_, _ = w.Write([]byte(left))
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	put := func(tenantID, sha string, again bool) error {
		calls = nil
		return ReleaseAPI{App: c}.TagRelease(context.Background(), tenantID, bson.NewObjectID(), "acme/portal", sha, again)
	}
	require.NoError(t, put("alice", productionSHA, false))
	assert.Equal(t, []string{"create"}, calls)
	assert.Equal(t, map[string]any{"contents": "write", "workflows": "write"}, asked["permissions"])
	assert.Equal(t, []any{"portal"}, asked["repositories"])
	assert.Equal(t, map[string]any{"ref": tag, "sha": productionSHA}, sent)

	// Again: a new push event needs the old tag gone, which it may be already.
	require.NoError(t, put("alice", productionSHA, true))
	assert.Equal(t, []string{"remove", "create"}, calls)
	removed, left = http.StatusUnprocessableEntity, `{"message":"Reference does not exist"}`
	require.NoError(t, put("alice", productionSHA, true))
	for code, why := range map[int]string{http.StatusForbidden: `{}`, http.StatusNotFound: `{}`, http.StatusUnprocessableEntity: `{"message":"Repository rule violations found"}`} {
		removed, left = code, why
		err = put("alice", productionSHA, true)
		require.Error(t, err)
		require.NotErrorIs(t, err, release.ErrOldTagGone)
		assert.Equal(t, []string{"remove"}, calls)
	}
	removed, left = http.StatusNoContent, ""
	created = http.StatusBadGateway
	require.ErrorIs(t, put("alice", productionSHA, true), release.ErrOldTagGone)
	require.NotErrorIs(t, put("alice", productionSHA, false), release.ErrOldTagGone)

	created, body = http.StatusUnprocessableEntity, `{"message":"Reference already exists"}`
	require.NoError(t, put("alice", productionSHA, false))
	err = put("alice", productionSHA, true)
	require.Error(t, err)
	require.NotErrorIs(t, err, release.ErrOldTagGone, "GitHub still has the old one")
	body = `{"message":"Object does not exist"}`
	require.Error(t, put("alice", productionSHA, false))
	created = http.StatusForbidden
	require.Error(t, put("alice", productionSHA, false))

	require.ErrorIs(t, put("bob", productionSHA, false), ErrAppNoAccess)
	require.Error(t, put("alice", "abc", false), "not a full commit")
	assert.Empty(t, calls)
}
