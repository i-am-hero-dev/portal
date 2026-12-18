package github

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	tierMainSHA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tierFeatureSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// tierServer is GitHub for tggo/iamhero.dev: default branch "main" at
// tierMainSHA with one tier.yaml, and a feature branch that holds another one.
// It records every ref the contents endpoint was asked for.
func tierServer(t *testing.T, b64 string, withFile bool, refs *[]string) *httptest.Server {
	t.Helper()
	base := fakeGitHub(t, keyOf(t, b64), &map[string]any{})
	t.Cleanup(base.Close)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/tggo/iamhero.dev":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case "/repos/tggo/iamhero.dev/git/ref/heads/main":
			_, _ = w.Write([]byte(`{"object":{"sha":"` + tierMainSHA + `"}}`))
		case "/repos/tggo/iamhero.dev/contents/.iamhero/tier.yaml":
			ref := r.URL.Query().Get("ref")
			*refs = append(*refs, ref)
			require.Equal(t, "token ghs_x", r.Header.Get("Authorization"))
			switch {
			case !withFile:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"Not Found"}`))
			case ref == tierFeatureSHA:
				_, _ = w.Write([]byte(`{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString([]byte("tiers:\n  - name: feature\n")) + `"}`))
			default:
				enc := base64.StdEncoding.EncodeToString([]byte("tiers:\n  - name: main\n"))
				_, _ = w.Write([]byte(`{"type":"file","encoding":"base64","content":"` + enc[:8] + "\\n" + enc[8:] + `"}`))
			}
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
}

func tierFiles(t *testing.T, srv *httptest.Server, b64 string) TierFiles {
	t.Helper()
	c, err := NewAppClient("123", b64, bound{42: {"alice"}})
	require.NoError(t, err)
	c.APIURL = srv.URL
	return TierFiles{App: c}
}

// A branch cannot change the rules: only the default branch head is asked.
func TestTierFiles_ReadsOnlyTheDefaultBranchHead(t *testing.T) {
	b64, _ := testKey(t)
	var refs []string
	files := tierFiles(t, tierServer(t, b64, true, &refs), b64)

	got, err := files.ReadTierFile(context.Background(), "alice", "tggo/iamhero.dev", "")
	require.NoError(t, err)
	assert.True(t, got.Found)
	assert.Equal(t, tierMainSHA, got.HeadSHA)
	assert.Equal(t, "tiers:\n  - name: main\n", string(got.Content), "the default branch copy, not the feature branch's")
	assert.Equal(t, []string{tierMainSHA}, refs)
}

// A repo name that climbs out of the URL's route is refused before any call.
func TestTierFiles_PathStepRepoNamesAreRefused(t *testing.T) {
	b64, _ := testKey(t)
	var refs []string
	files := tierFiles(t, tierServer(t, b64, true, &refs), b64)
	for _, repo := range []string{"../x", "tggo/..", "./x", "tggo/.", ".."} {
		_, err := files.ReadTierFile(context.Background(), "alice", repo, "")
		require.Error(t, err, repo)
	}
	assert.Empty(t, refs, "nothing was fetched")
}

func TestTierFiles_UnchangedHeadFetchesNothing(t *testing.T) {
	b64, _ := testKey(t)
	var refs []string
	files := tierFiles(t, tierServer(t, b64, true, &refs), b64)

	got, err := files.ReadTierFile(context.Background(), "alice", "tggo/iamhero.dev", tierMainSHA)
	require.NoError(t, err)
	assert.True(t, got.Unchanged)
	assert.Empty(t, refs)
}

func TestTierFiles_MissingFileAndNoAccess(t *testing.T) {
	b64, _ := testKey(t)
	var refs []string
	files := tierFiles(t, tierServer(t, b64, false, &refs), b64)

	got, err := files.ReadTierFile(context.Background(), "alice", "tggo/iamhero.dev", "")
	require.NoError(t, err)
	assert.False(t, got.Found)

	_, err = files.ReadTierFile(context.Background(), "mallory", "tggo/iamhero.dev", "")
	require.ErrorIs(t, err, ErrAppNoAccess, "an installation not bound to the tenant")
	_, err = files.ReadTierFile(context.Background(), "alice", "nope", "")
	require.Error(t, err)
}
