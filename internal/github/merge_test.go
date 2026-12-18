package github

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/automerge"
)

const mergeSHA = "1111111111111111111111111111111111111111"

// mergeServerWithKey is GitHub for tggo/iamhero.dev PR 7; mergeStatus is the answer
// to the merge call.
func mergeServerWithKey(t *testing.T, b64 string, asked *map[string]any, merged *map[string]string, mergeStatus int) *httptest.Server {
	t.Helper()
	key := keyOf(t, b64)
	base := fakeGitHub(t, key, asked)
	t.Cleanup(base.Close)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/tggo/iamhero.dev/pulls/7" && r.Method == http.MethodGet:
			require.Equal(t, "token ghs_x", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"number":7,"state":"open","merged":false,"draft":false,"mergeable_state":"clean","changed_files":2,"head":{"sha":"` + mergeSHA + `","ref":"hero/HERO-9","repo":{"full_name":"tggo/iamhero.dev"}},"base":{"ref":"main","repo":{"full_name":"tggo/iamhero.dev","default_branch":"main"}}}`))
		case r.URL.Path == "/repos/tggo/iamhero.dev/pulls/7/files":
			assert.Equal(t, "100", r.URL.Query().Get("per_page"))
			_, _ = w.Write([]byte(`[{"filename":"a.go"},{"filename":"ci.yml","previous_filename":".github/ci.yml"}]`))
		case r.URL.Path == "/repos/tggo/iamhero.dev/commits/"+mergeSHA+"/check-runs":
			assert.Equal(t, "100", r.URL.Query().Get("per_page"))
			_, _ = w.Write([]byte(`{"total_count":2,"check_runs":[{"name":"test","status":"completed","conclusion":"success","app":{"id":15368}},{"name":"lint","status":"in_progress","conclusion":null}]}`))
		case r.URL.Path == "/repos/tggo/iamhero.dev/pulls/7/merge" && r.Method == http.MethodPut:
			require.NoError(t, json.NewDecoder(r.Body).Decode(merged))
			w.WriteHeader(mergeStatus)
			if mergeStatus == http.StatusOK {
				_, _ = w.Write([]byte(`{"merged":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"message":"Head branch was modified"}`))
		default:
			// the App JWT and token endpoints
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
}

// keyOf parses the key testKey made.
func keyOf(t *testing.T, b64 string) *rsa.PrivateKey {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	require.NoError(t, err)
	k, err := jwt.ParseRSAPrivateKeyFromPEM(raw)
	require.NoError(t, err)
	return k
}

func mergeAPI(t *testing.T, srv *httptest.Server, key string) MergeAPI {
	t.Helper()
	c, err := NewAppClient("123", key, bound{42: {"alice"}})
	require.NoError(t, err)
	c.APIURL = srv.URL
	return MergeAPI{App: c}
}

func TestMergeAPI_ReadsPRAndChecksAndSquashMergesTheJudgedHead(t *testing.T) {
	var asked map[string]any
	var merged map[string]string
	b64, _ := testKey(t)
	srv := mergeServerWithKey(t, b64, &asked, &merged, http.StatusOK)
	api := mergeAPI(t, srv, b64)
	ctx := context.Background()

	repo, err := api.Open(ctx, "alice", "tggo/iamhero.dev")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"contents": "write", "pull_requests": "write", "checks": "read"}, asked["permissions"], "the token can merge and read checks, nothing else")
	assert.Equal(t, []any{"iamhero.dev"}, asked["repositories"])

	pr, err := repo.PullRequest(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, automerge.PRState{
		Open: true, MergeableState: "clean", HeadSHA: mergeSHA, HeadRef: "hero/HERO-9",
		ChangedFiles: 2, FileRecords: 2, Files: []string{"a.go", "ci.yml", ".github/ci.yml"},
		BaseRef: "main", DefaultBranch: "main", BaseRepo: "tggo/iamhero.dev", HeadRepo: "tggo/iamhero.dev",
	}, pr, "both names of a rename are listed")

	checks, total, err := repo.CheckRuns(ctx, mergeSHA)
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Equal(t, []automerge.Check{{Name: "test", Status: "completed", Conclusion: "success", AppID: 15368}, {Name: "lint", Status: "in_progress"}}, checks)

	require.NoError(t, repo.Merge(ctx, 7, mergeSHA, "HERO-9: x (#7)"))
	assert.Equal(t, map[string]string{"merge_method": "squash", "sha": mergeSHA, "commit_title": "HERO-9: x (#7)"}, merged)
}

func TestMergeAPI_RefusalsAndBadInput(t *testing.T) {
	var asked map[string]any
	var merged map[string]string
	b64, _ := testKey(t)
	srv := mergeServerWithKey(t, b64, &asked, &merged, http.StatusConflict)
	api := mergeAPI(t, srv, b64)
	ctx := context.Background()

	repo, err := api.Open(ctx, "alice", "tggo/iamhero.dev")
	require.NoError(t, err)
	err = repo.Merge(ctx, 7, mergeSHA, "t")
	require.ErrorIs(t, err, automerge.ErrMergeRefused, "a moved head is a verdict, not a retry")
	assert.Contains(t, err.Error(), "Head branch was modified")

	_, err = api.Open(ctx, "mallory", "tggo/iamhero.dev")
	require.ErrorIs(t, err, automerge.ErrNoAccess, "an installation not bound to the tenant")
	_, err = api.Open(ctx, "alice", "other/repo")
	require.ErrorIs(t, err, automerge.ErrNoAccess, "the App is not installed there")

	require.Error(t, api.App.SquashMerge(ctx, "t", "tggo", "..", 7, mergeSHA, "t"), "a path step is refused")
	require.Error(t, api.App.SquashMerge(ctx, "t", "tggo", "x", 7, "abc", "t"), "only a full sha")
	_, err = api.App.GetPR(ctx, "t", "tggo", "x", 0)
	require.Error(t, err)
}
