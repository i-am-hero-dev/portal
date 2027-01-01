package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

const productionSHA = "0000000000000000000000000000000000000000"

// branchServer is GitHub for acme/portal whose main has total commits after
// production. The first page carries a big diff, as GitHub's does.
func branchServer(t *testing.T, b64 string, total int, asked *map[string]any) *httptest.Server {
	t.Helper()
	base := fakeGitHub(t, keyOf(t, b64), asked)
	t.Cleanup(base.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/portal":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case "/repos/acme/portal/git/ref/heads/main":
			_, _ = w.Write([]byte(`{"object":{"sha":"` + tierMainSHA + `"}}`))
		case "/repos/acme/portal/compare/" + productionSHA + "..." + tierMainSHA:
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			out := map[string]any{"total_commits": total}
			commits := []any{}
			for i := (page - 1) * comparePage; i < min(total, page*comparePage); i++ {
				commits = append(commits, map[string]any{
					"sha": fmt.Sprintf("%040x", i+1), "commit": map[string]any{"message": fmt.Sprintf("feat: %d (DEMO-%d)\n\nbody", i, i)},
					"parents": []any{map[string]any{"sha": fmt.Sprintf("%040x", i)}},
				})
			}
			if out["commits"] = commits; page == 1 {
				out["files"] = []any{map[string]any{"patch": strings.Repeat("x", 3<<20)}}
			}
			assert.NoError(t, json.NewEncoder(w).Encode(out))
		case "/repos/acme/portal/commits": // the history: 230 commits, the newest first
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			commits := []any{}
			for i := (page - 1) * comparePage; i < min(230, page*comparePage) && r.URL.Query().Get("sha") == productionSHA; i++ {
				commits = append(commits, map[string]any{"sha": fmt.Sprintf("%040x", i)})
			}
			assert.NoError(t, json.NewEncoder(w).Encode(commits))
		case "/repos/acme/portal/commits/" + tierMainSHA + "/check-runs":
			_, _ = w.Write([]byte(`{"total_count":2,"check_runs":[{"name":"tests","status":"completed","conclusion":"success","app":{"id":15368}},{"name":"tests","status":"completed","conclusion":"success","app":{"id":99}}]}`))
		default:
			if strings.Contains(r.URL.Path, "/compare/") {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"Not Found"}`))
				return
			}
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func openRelease(t *testing.T, total int, asked *map[string]any) release.Repo {
	t.Helper()
	b64, _ := testKey(t)
	srv := branchServer(t, b64, total, asked)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	repo, err := ReleaseAPI{App: c}.Open(context.Background(), "alice", bson.NewObjectID(), "acme/portal")
	require.NoError(t, err)
	return repo
}

func TestReleaseAPI_ReadsEveryPageWithAReadOnlyToken(t *testing.T) {
	asked := map[string]any{}
	repo := openRelease(t, 230, &asked)
	b, err := repo.Since(context.Background(), productionSHA, 500)
	require.NoError(t, err)
	assert.Equal(t, "main", b.Name)
	assert.Equal(t, tierMainSHA, b.Head)
	assert.True(t, b.Known)
	require.Len(t, b.Commits, 230)
	assert.Equal(t, fmt.Sprintf("%040x", 230), b.Commits[229].SHA)
	assert.Equal(t, []string{fmt.Sprintf("%040x", 229)}, b.Commits[229].Parents)
	assert.Equal(t, map[string]any{"contents": "read", "checks": "read"}, asked["permissions"])

	b, err = repo.Since(context.Background(), productionSHA, 200)
	require.NoError(t, err)
	assert.Empty(t, b.Commits, "over the limit")
	assert.Equal(t, 230, b.Total)

	b, err = repo.Since(context.Background(), tierFeatureSHA, 500)
	require.NoError(t, err)
	assert.False(t, b.Known, "the repo has no such commit")
}

func TestReleaseAPI_OnlyTrustedAppsCount(t *testing.T) {
	got, err := openRelease(t, 1, &map[string]any{}).Checks(context.Background(), tierMainSHA)
	require.NoError(t, err)
	assert.Equal(t, []model.Check{{Name: "tests", Status: "completed", Conclusion: "success"}}, got)
}

func TestHistory_ReadsEveryPageUpToTheLimit(t *testing.T) {
	repo := openRelease(t, 1, &map[string]any{})
	for limit, want := range map[int]int{300: 230, 150: 150, 200: 200} {
		got, err := repo.History(context.Background(), productionSHA, limit)
		require.NoError(t, err)
		require.Len(t, got, want)
		assert.Equal(t, []string{productionSHA, fmt.Sprintf("%040x", want-1)}, []string{got[0], got[want-1]})
	}
}
