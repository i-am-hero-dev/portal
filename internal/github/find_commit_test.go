package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reaction"
)

func TestCommitFinder(t *testing.T) {
	full, merge, button, loop := strings.Repeat("ab", 20), strings.Repeat("cd", 20), strings.Repeat("ef", 20), strings.Repeat("12", 20)
	root, onRoot := strings.Repeat("34", 20), strings.Repeat("56", 20)
	row := func(n int) string { return fmt.Sprintf("%040d", n) } // n commits of GitHub in a row, on top of full
	b64, _ := testKey(t)
	base := fakeGitHub(t, keyOf(t, b64), &map[string]any{})
	t.Cleanup(base.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := strings.TrimPrefix(r.URL.Path, "/repos/acme/portal/commits/")
		switch at {
		case r.URL.Path:
			base.Config.Handler.ServeHTTP(w, r)
		case full, full[:8]:
			_, _ = w.Write([]byte(`{"sha":"` + full + `","commit":{"committer":{"date":"2026-12-24T10:00:00Z"}}}`))
		case merge: // main merged into the branch, on top of a commit of GitHub
			_, _ = w.Write([]byte(`{"sha":"` + merge + `","parents":[{"sha":"` + button + `"},{"sha":"` + strings.Repeat("99", 20) + `"}],"commit":{"committer":{"date":"2026-12-24T12:00:00Z"}}}`))
		case button:
			_, _ = w.Write([]byte(`{"sha":"` + button + `","parents":[{"sha":"` + full + `"}],"committer":{"login":"web-flow"},"commit":{"committer":{"date":"2026-12-24T11:00:00Z"}}}`))
		case loop:
			_, _ = w.Write([]byte(`{"sha":"` + loop + `","parents":[{"sha":"` + loop + `"},{"sha":"` + full + `"}],"commit":{"committer":{"date":"2026-12-24T13:00:00Z"}}}`))
		case root: // the first commit of a repo that was made on GitHub
			_, _ = w.Write([]byte(`{"sha":"` + root + `","parents":[],"committer":{"login":"web-flow"},"commit":{"committer":{"date":"2026-12-24T08:00:00Z"}}}`))
		case onRoot:
			_, _ = w.Write([]byte(`{"sha":"` + onRoot + `","parents":[{"sha":"` + root + `"}],"committer":{"login":"web-flow"},"commit":{"committer":{"date":"2026-12-24T09:00:00Z"}}}`))
		case row(1), row(2), row(3), row(4), row(5), row(6), row(7), row(8), row(9), row(10), row(11):
			n, _ := strconv.Atoi(at)
			below := full
			if n > 1 {
				below = row(n - 1)
			}
			_, _ = w.Write([]byte(`{"sha":"` + row(n) + `","parents":[{"sha":"` + below + `"}],"committer":{"login":"web-flow"},"commit":{"committer":{"date":"2026-12-24T14:00:00Z"}}}`))
		case "dead0000":
			_, _ = w.Write([]byte(`{"sha":"` + full + `"}`))
		default:
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"No commit found for SHA"}`))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	find := func(repo, sha string) (reaction.Commit, error) {
		return CommitFinder{App: c}.Find(context.Background(), "alice", repo, sha)
	}

	got, err := find("acme/portal", full[:8])
	require.NoError(t, err)
	assert.Equal(t, full, got.SHA, "a short hash is made full")
	assert.Equal(t, 10, got.At.Hour())
	assert.Equal(t, got.At, got.WorkAt)

	got, err = find("acme/portal", merge)
	require.NoError(t, err)
	assert.Equal(t, merge, got.SHA)
	assert.Equal(t, []int{12, 10}, []int{got.At.Hour(), got.WorkAt.Hour()}, "neither the merge nor the commit of GitHub says who worked")
	got, err = find("acme/portal", loop)
	require.NoError(t, err)
	assert.True(t, got.WorkUnknown, "the search ends")
	assert.True(t, got.WorkAt.IsZero())

	got, err = find("acme/portal", row(10))
	require.NoError(t, err)
	assert.Equal(t, []int{14, 10}, []int{got.At.Hour(), got.WorkAt.Hour()}, "the work is right below the longest row")
	assert.False(t, got.WorkUnknown)
	got, err = find("acme/portal", row(11))
	require.NoError(t, err)
	assert.Equal(t, 14, got.At.Hour())
	assert.True(t, got.WorkUnknown, "one more: the time of the merge is no time of work")
	assert.True(t, got.WorkAt.IsZero())

	for at, hour := range map[string]int{root: 8, onRoot: 9} {
		got, err = find("acme/portal", at)
		require.NoError(t, err)
		assert.Equal(t, hour, got.At.Hour())
		assert.True(t, got.WorkUnknown, "GitHub made the first commit, and nothing is below it")
		assert.True(t, got.WorkAt.IsZero())
	}

	_, err = find("acme/portal", "1234567")
	require.ErrorIs(t, err, reaction.ErrNoCommit)
	_, err = find("acme/portal", "dead0000")
	require.Error(t, err)
	require.NotErrorIs(t, err, reaction.ErrNoCommit, "an answer about another commit is an error, not a miss")
	for _, bad := range [][2]string{{"acme", full}, {"acme/portal", "../../x"}, {"acme/portal", "main"}} {
		_, err = find(bad[0], bad[1])
		require.Error(t, err, bad)
	}
}
