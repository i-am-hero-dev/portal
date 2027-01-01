package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/prpolicy"
)

// filesGitHub is one pull request of acme/portal with n changed files.
type filesGitHub struct {
	n int
	// renameAt is the record that is a rename out of .github/.
	renameAt int
	// broken is the page that GitHub fails on.
	broken int
	// heads are the head commits of the reads in turn, the last one stays.
	heads []string
	// bases are the base commits in the same way.
	bases []string
	// repos are the names of the target repo in the same way.
	repos []string
	reads int
	pages []string
	big   bool
}

func (g *filesGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/files") {
		head := g.heads[min(g.reads, len(g.heads)-1)]
		base := ""
		if len(g.bases) > 0 {
			base = g.bases[min(g.reads, len(g.bases)-1)]
		}
		repo := "acme/portal"
		if len(g.repos) > 0 {
			repo = g.repos[min(g.reads, len(g.repos)-1)]
		}
		g.reads++
		_, _ = fmt.Fprintf(w, `{"number":7,"state":"open","changed_files":%d,"head":{"sha":%q},"base":{"sha":%q,"ref":"main","repo":{"full_name":%q,"default_branch":"main"}}}`, g.n, head, base, repo)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	g.pages = append(g.pages, r.URL.Query().Get("page"))
	if page == g.broken {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	list := []map[string]string{}
	for i := (page-1)*100 + 1; i <= min(page*100, g.n); i++ {
		f := map[string]string{"filename": fmt.Sprintf("f%d", i)}
		if i == g.renameAt {
			f["previous_filename"] = ".github/old.yml"
		}
		if g.big {
			f["patch"] = strings.Repeat("p", 20_000)
		}
		list = append(list, f)
	}
	_ = json.NewEncoder(w).Encode(list)
}

func (g *filesGitHub) client(t *testing.T) *AppClient {
	t.Helper()
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	if g.heads == nil {
		g.heads = []string{"a"}
	}
	return &AppClient{APIURL: srv.URL, http: srv.Client(), now: time.Now}
}

func TestPRWithFiles_ReadsEveryPage(t *testing.T) {
	for _, tc := range []struct{ n, pages, records int }{{0, 0, 0}, {99, 1, 99}, {100, 2, 100}, {101, 2, 101}, {300, 3, 300}, {301, 0, 0}} {
		g := &filesGitHub{n: tc.n, renameAt: 100, big: tc.n == 101}
		pr, files, err := g.client(t).prWithFiles(t.Context(), "t", "acme", "portal", 7)
		require.NoError(t, err, tc.n)
		assert.Equal(t, tc.n, pr.ChangedFiles)
		assert.Equal(t, tc.records, files.records, tc.n)
		assert.Len(t, g.pages, tc.pages, tc.n)
		if tc.records >= 100 { // the last record of page 1
			assert.Contains(t, files.names, ".github/old.yml", tc.n)
			assert.Len(t, files.names, tc.records+1, "a rename has two names and is one record")
		}
	}
}

func TestPRWithFiles_ABrokenPageIsNoShortList(t *testing.T) {
	g := &filesGitHub{n: 150, broken: 2}
	_, _, err := g.client(t).prWithFiles(t.Context(), "t", "acme", "portal", 7)
	require.ErrorContains(t, err, "502")
}

func TestPRWithFiles_APushBetweenTheReadsStartsAgain(t *testing.T) {
	g := &filesGitHub{n: 150, heads: []string{"a", "b"}}
	pr, files, err := g.client(t).prWithFiles(t.Context(), "t", "acme", "portal", 7)
	require.NoError(t, err)
	assert.Equal(t, "b", pr.Head.SHA)
	assert.Equal(t, 150, files.records)
	assert.Equal(t, []string{"1", "2", "1", "2"}, g.pages, "the first list is thrown away")

	g = &filesGitHub{n: 150, bases: []string{"m", "n"}}
	pr, _, err = g.client(t).prWithFiles(t.Context(), "t", "acme", "portal", 7)
	require.NoError(t, err)
	assert.Equal(t, "n", pr.Base.SHA)
	assert.Equal(t, []string{"1", "2", "1", "2"}, g.pages, "a new base is another change")

	g = &filesGitHub{n: 150, repos: []string{"acme/portal", "acme/new"}}
	pr, _, err = g.client(t).prWithFiles(t.Context(), "t", "acme", "portal", 7)
	require.NoError(t, err)
	assert.Equal(t, "acme/new", pr.Base.Repo.FullName)
	assert.Equal(t, []string{"1", "2", "1", "2"}, g.pages, "only the target repo has another name")

	g = &filesGitHub{n: 1, heads: []string{"a", "b", "c", "d", "e"}}
	_, _, err = g.client(t).prWithFiles(t.Context(), "t", "acme", "portal", 7)
	require.ErrorIs(t, err, errPRMoves)
}

func TestPullRequestRules_OnlyTheDefaultBranchCounts(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   prpolicy.Policy
		err    string
	}{
		"no file":  {status: http.StatusNotFound},
		"a list":   {http.StatusOK, "owner_merges: [infra/]", prpolicy.Policy{OwnerMerges: []string{"infra/"}}, ""},
		"unusable": {http.StatusOK, "nonsense: 1", prpolicy.Policy{}, "cannot be used"},
		"empty":    {status: http.StatusConflict},
		"a folder": {http.StatusAccepted, "", prpolicy.Policy{}, "cannot be used"},
		"down":     {http.StatusBadGateway, "", prpolicy.Policy{}, "502"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/acme/portal":
					_, _ = w.Write([]byte(`{"default_branch":"trunk"}`))
				case "/repos/acme/portal/git/ref/heads/trunk":
					if tc.status == http.StatusConflict {
						w.WriteHeader(tc.status)
						return
					}
					_, _ = w.Write([]byte(`{"object":{"sha":"` + mergeSHA + `"}}`))
				case "/repos/acme/portal/contents/" + prpolicy.Path:
					assert.Equal(t, mergeSHA, r.URL.Query().Get("ref"))
					w.WriteHeader(tc.status)
					if tc.status == http.StatusAccepted {
						_, _ = w.Write([]byte(`{"type":"symlink"}`))
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"type": "file", "encoding": "base64", "content": []byte(tc.body)})
				default:
					t.Errorf("unexpected %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			got, err := (&AppClient{APIURL: srv.URL, http: srv.Client(), now: time.Now}).pullRequestRules(t.Context(), "t", "acme", "portal")
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
