package github

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
)

const mergeSHA = "1111111111111111111111111111111111111111"

// mergeServerWithKey is GitHub for acme/portal PR 7; mergeStatus is the answer
// to the merge call.
func mergeServerWithKey(t *testing.T, b64 string, asked *map[string]any, merged *map[string]string, mergeStatus int) *httptest.Server {
	t.Helper()
	key := keyOf(t, b64)
	base := fakeGitHub(t, key, asked)
	t.Cleanup(base.Close)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/acme/portal/pulls/7" && r.Method == http.MethodGet:
			require.Equal(t, "token ghs_x", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"number":7,"state":"open","merged":false,"draft":false,"mergeable_state":"clean","changed_files":2,"head":{"sha":"` + mergeSHA + `","ref":"hero/HERO-9","repo":{"full_name":"acme/portal"}},"base":{"ref":"main","repo":{"full_name":"acme/portal","default_branch":"main"}}}`))
		case r.URL.Path == "/repos/acme/portal/pulls/8":
			_, _ = w.Write([]byte(`{"number":8,"state":"closed","merged":true,"merge_commit_sha":"c0ffee","commits":3,"head":{"sha":"` + mergeSHA + `"},"base":{"ref":"next","repo":{"default_branch":"main"}}}`))
		case r.URL.Path == "/repos/acme/portal/pulls/7/commits":
			writeCommits(w, r)
		case r.URL.Path == "/repos/acme/portal/pulls/7/files":
			assert.Equal(t, "100", r.URL.Query().Get("per_page"))
			_, _ = w.Write([]byte(`[{"filename":"a.go"},{"filename":"ci.yml","previous_filename":".github/ci.yml"}]`))
		case r.URL.Path == "/repos/acme/portal/commits/"+mergeSHA+"/check-runs":
			assert.Equal(t, "100", r.URL.Query().Get("per_page"))
			_, _ = w.Write([]byte(`{"total_count":2,"check_runs":[{"name":"test","status":"completed","conclusion":"success","app":{"id":15368}},{"name":"lint","status":"in_progress","conclusion":null}]}`))
		case r.URL.Path == "/repos/acme/portal/pulls/7/merge" && r.Method == http.MethodPut:
			require.NoError(t, json.NewDecoder(r.Body).Decode(merged))
			w.WriteHeader(mergeStatus)
			if mergeStatus == http.StatusOK {
				_, _ = w.Write([]byte(`{"merged":true,"sha":"` + squashSHA + `"}`))
				return
			}
			_, _ = w.Write([]byte(`{"message":"Head branch was modified"}`))
		default:
			// the App JWT and token endpoints
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
}

// squashSHA is the commit that the merge makes.
const squashSHA = "2222222222222222222222222222222222222222"

// writeCommits answers with two pages of commits, the first over 1 MB, the last commit a
// merge.
func writeCommits(w http.ResponseWriter, r *http.Request) {
	list := []string{}
	if r.URL.Query().Get("page") == "1" {
		for range 100 {
			list = append(list, `{"commit":{"message":"fix: x","verification":{"payload":"`+strings.Repeat("p", 15_000)+`"}},"parents":[{"sha":"a"}]}`)
		}
	} else {
		one := `{"commit":{"message":"fix: y"},"parents":[{"sha":"a"}]}`
		list = append(list, one, one, `{"sha":"`+mergeSHA+`","commit":{"message":"Merge main"},"parents":[{"sha":"a"},{"sha":"b"}]}`)
	}
	_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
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
	c, err := NewAppClient("123", key, bound(t, bindings{42: {"alice"}}))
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

	repo, err := api.Open(ctx, "alice", bson.NilObjectID, "acme/portal")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"contents": "write", "pull_requests": "write", "checks": "read"}, asked["permissions"], "the token can merge and read checks, nothing else")
	assert.Equal(t, []any{"portal"}, asked["repositories"])

	pr, err := repo.PullRequest(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, automerge.PRState{
		Open: true, MergeableState: "clean", HeadSHA: mergeSHA, HeadRef: "hero/HERO-9",
		ChangedFiles: 2, FileRecords: 2, Files: []string{"a.go", "ci.yml", ".github/ci.yml"},
		BaseRef: "main", DefaultBranch: "main", BaseRepo: "acme/portal", HeadRepo: "acme/portal",
	}, pr, "both names of a rename are listed")

	checks, total, err := repo.CheckRuns(ctx, mergeSHA)
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Equal(t, []automerge.Check{{Name: "test", Status: "completed", Conclusion: "success", AppID: 15368}, {Name: "lint", Status: "in_progress"}}, checks)

	commits, err := repo.Commits(ctx, 7)
	require.NoError(t, err)
	require.Len(t, commits, 103, "all pages")
	assert.Equal(t, automerge.Commit{Message: "fix: x"}, commits[0])
	assert.Equal(t, automerge.Commit{Message: "Merge main", Merge: true}, commits[102])

	sha, err := repo.Merge(ctx, 7, mergeSHA, automerge.Message{Title: "fix: x (HERO-9) (#7)", Body: "Why: y"})
	require.NoError(t, err)
	assert.Equal(t, squashSHA, sha)
	assert.Equal(t, map[string]string{"merge_method": "squash", "sha": mergeSHA, "commit_title": "fix: x (HERO-9) (#7)", "commit_message": "Why: y"}, merged)
}

func TestMergeAPI_RefusalsAndBadInput(t *testing.T) {
	var asked map[string]any
	var merged map[string]string
	b64, _ := testKey(t)
	srv := mergeServerWithKey(t, b64, &asked, &merged, http.StatusConflict)
	api := mergeAPI(t, srv, b64)
	ctx := context.Background()

	repo, err := api.Open(ctx, "alice", bson.NilObjectID, "acme/portal")
	require.NoError(t, err)
	_, err = repo.Merge(ctx, 7, mergeSHA, automerge.Message{Title: "t"})
	require.ErrorIs(t, err, automerge.ErrMergeRefused, "a moved head is a verdict, not a retry")
	assert.Contains(t, err.Error(), "Head branch was modified")

	_, err = api.Open(ctx, "mallory", bson.NilObjectID, "acme/portal")
	require.ErrorIs(t, err, automerge.ErrNoAccess, "an installation not bound to the tenant")
	_, err = api.Open(ctx, "alice", bson.NilObjectID, "other/repo")
	require.ErrorIs(t, err, automerge.ErrNoAccess, "the App is not installed there")

	_, err = api.App.SquashMerge(ctx, "t", "acme", "..", 7, mergeSHA, automerge.Message{Title: "t"})
	require.Error(t, err, "a path step is refused")
	_, err = api.App.SquashMerge(ctx, "t", "acme", "x", 7, "abc", automerge.Message{Title: "t"})
	require.Error(t, err, "only a full sha")
	_, err = api.App.GetPR(ctx, "t", "acme", "x", 0)
	require.Error(t, err)
}
