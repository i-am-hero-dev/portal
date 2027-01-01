package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/prcommits"
)

func TestPRCommitsAPI_ListsWithATokenThatOnlyReads(t *testing.T) {
	var asked map[string]any
	var merged map[string]string
	b64, _ := testKey(t)
	srv := mergeServerWithKey(t, b64, &asked, &merged, http.StatusOK)
	api := PRCommitsAPI{App: mergeAPI(t, srv, b64).App}

	list, err := api.PRCommits(t.Context(), "alice", "acme/portal", 7)
	require.NoError(t, err)
	require.Len(t, list, 103, "all pages")
	require.Equal(t, prcommits.Commit{SHA: mergeSHA, Message: "Merge main", Parents: []string{"a", "b"}}, list[102])
	require.Equal(t, map[string]any{"contents": "read", "pull_requests": "read"}, asked["permissions"])

	_, err = api.PRCommits(t.Context(), "mallory", "acme/portal", 7)
	require.ErrorIs(t, err, prcommits.ErrNoAccess, "the installation is not theirs")
}

func TestAppClient_HistoryOfACommit(t *testing.T) {
	total := 103
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/repos/acme/portal/commits", r.URL.Path)
		assert.Equal(t, mergeSHA, r.URL.Query().Get("sha"))
		page := 0
		_, err := fmt.Sscan(r.URL.Query().Get("page"), &page)
		assert.NoError(t, err)
		list := []map[string]any{}
		for i := (page - 1) * 100; i < min(page*100, total); i++ {
			list = append(list, map[string]any{"sha": fmt.Sprint(i), "parents": []map[string]string{{"sha": fmt.Sprint(i + 1)}}})
		}
		assert.NoError(t, json.NewEncoder(w).Encode(list))
	}))
	defer srv.Close()
	app := &AppClient{APIURL: srv.URL, now: time.Now, http: srv.Client()}

	list, err := app.listHistory(t.Context(), "t", "acme", "portal", mergeSHA)
	require.NoError(t, err)
	require.Len(t, list, 103, "all pages")
	require.Equal(t, "103", list[102].Parents[0].SHA)

	total = 5000
	list, err = app.listHistory(t.Context(), "t", "acme", "portal", mergeSHA)
	require.NoError(t, err)
	require.Len(t, list, maxHistory)

	_, err = app.listHistory(t.Context(), "t", "acme", "portal", strings.Repeat("a", 7))
	require.Error(t, err, "a short sha can become another commit")
}

// The comparison behind the commits of a pull request is read to its last page, also far
// past what GitHub lists for a pull request, so a commit at either end ties its task.
func TestAppClient_ACompareIsReadToTheEnd(t *testing.T) {
	const total = 1201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := 0
		_, err := fmt.Sscan(r.URL.Query().Get("page"), &page)
		assert.NoError(t, err)
		list := []map[string]any{}
		for i := (page - 1) * comparePage; i < min(page*comparePage, total); i++ {
			list = append(list, map[string]any{"sha": fmt.Sprint(i)})
		}
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"total_commits": total, "commits": list}))
	}))
	defer srv.Close()
	app := &AppClient{APIURL: srv.URL, now: time.Now, http: srv.Client()}

	list, n, known, err := app.NewestBetween(t.Context(), "t", "acme", "portal", mergeSHA, strings.Repeat("b", 40))
	require.NoError(t, err)
	require.True(t, known)
	require.Equal(t, total, n)
	require.Len(t, list, total, "every page")
	require.Equal(t, "1200", list[total-1].SHA)
}

// GitHub counts and lists no more than the newest 10,000. Only ahead_by tells of the others.
func TestAppClient_AComparisonThatGitHubCutsOff(t *testing.T) {
	const listed, ahead = 10_000, 10_001
	pages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		list := make([]map[string]any, comparePage)
		for i := range list {
			list[i] = map[string]any{"sha": fmt.Sprint(ahead - listed + pages*comparePage + i)}
		}
		pages++
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"total_commits": listed, "ahead_by": ahead, "commits": list}))
	}))
	defer srv.Close()
	app := &AppClient{APIURL: srv.URL, now: time.Now, http: srv.Client()}
	head := strings.Repeat("b", 40)

	list, n, known, err := app.NewestBetween(t.Context(), "t", "acme", "portal", mergeSHA, head)
	require.NoError(t, err)
	require.True(t, known)
	require.Equal(t, ahead, n, "one is missing")
	require.Len(t, list, listed)
	require.Equal(t, "10000", list[listed-1].SHA, "up to the head")
	require.Equal(t, listed/comparePage, pages)

	list, n, known, err = app.CommitsBetween(t.Context(), "t", "acme", "portal", mergeSHA, head, listed)
	require.NoError(t, err)
	require.True(t, known)
	require.Equal(t, ahead, n, "more than the limit")
	require.Empty(t, list)
}
