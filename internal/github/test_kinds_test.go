package github

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/testtrain"
)

// kindsRepo is acme/portal with the answers of some paths replaced.
func kindsRepo(t *testing.T, answers map[string]string, refs *[]string) TestKinds {
	t.Helper()
	b64, _ := testKey(t)
	var others []string
	tier := tierServer(t, b64, false, &others)
	t.Cleanup(tier.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := answers[strings.TrimPrefix(r.URL.Path, "/repos/acme/portal/")]
		if !ok {
			tier.Config.Handler.ServeHTTP(w, r)
			return
		}
		if ref := r.URL.Query().Get("ref"); ref != "" {
			*refs = append(*refs, ref)
		}
		if body == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if body == "empty" {
			w.WriteHeader(http.StatusConflict)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return TestKinds{App: tierFiles(t, srv, b64).App}
}

func TestTestKinds_OnlyOfTheDefaultBranch(t *testing.T) {
	const at = "contents/" + testtrain.KindsPath
	file := func(text string) string {
		return `{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}`
	}
	var refs []string
	got, err := kindsRepo(t, map[string]string{at: file("kinds:\n  unit:\n    paths: ['**']\n    command: make test\n    limit: 5m\n")}, &refs).Kinds(t.Context(), "alice", "acme/portal")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "make test", got[0].Command)
	assert.Equal(t, []string{tierMainSHA}, refs)

	got, err = kindsRepo(t, map[string]string{at: ""}, &refs).Kinds(t.Context(), "alice", "acme/portal")
	require.NoError(t, err)
	assert.Empty(t, got, "a repo without the file has no tests")

	for name, body := range map[string]string{"bad text": file("kinds: 7"), "a folder": `[]`, "a link": `{"type":"symlink","target":"x"}`} {
		_, err = kindsRepo(t, map[string]string{at: body}, &refs).Kinds(t.Context(), "alice", "acme/portal")
		require.ErrorIs(t, err, testtrain.ErrKinds, name)
	}
	got, err = kindsRepo(t, map[string]string{"git/ref/heads/main": "empty"}, &refs).Kinds(t.Context(), "alice", "acme/portal")
	require.NoError(t, err, "a repo without a commit")
	assert.Empty(t, got)
	_, err = kindsRepo(t, nil, &refs).Kinds(t.Context(), "mallory", "acme/portal")
	require.NoError(t, err, "a repo that the App may not read names no tests")
	_, err = kindsRepo(t, nil, &refs).Kinds(t.Context(), "alice", "portal")
	require.Error(t, err)
}

func TestTestKinds_Files(t *testing.T) {
	pull := func(sha string, changed string) string {
		return `{"number":7,"state":"open","changed_files":` + changed + `,"head":{"sha":"` + sha + `"}}`
	}
	var refs []string
	answers := map[string]string{
		"pulls/7": pull(tierFeatureSHA, "1"), "pulls/7/files": `[{"filename":"new.go","previous_filename":"old.templ"}]`,
		"commits/" + tierMainSHA: `{"files":[{"filename":"a.go"}]}`, "commits/" + tierFeatureSHA: `{"files":[{"filename":"b.css"}]}`,
	}
	read := func(h *testtrain.Head) (names []string, complete bool) {
		h.Repo = "acme/portal"
		names, complete, err := kindsRepo(t, answers, &refs).Files(t.Context(), "alice", h)
		require.NoError(t, err)
		return names, complete
	}
	names, complete := read(&testtrain.Head{SHA: tierFeatureSHA, PR: 7})
	assert.Equal(t, []string{"new.go", "old.templ"}, names)
	assert.True(t, complete)
	_, complete = read(&testtrain.Head{SHA: tierMainSHA, PR: 7})
	assert.False(t, complete, "pushed again: these are the files of another commit")
	answers["pulls/7"] = pull(tierFeatureSHA, "2")
	_, complete = read(&testtrain.Head{SHA: tierFeatureSHA, PR: 7})
	assert.False(t, complete, "one file is not listed")

	names, complete = read(&testtrain.Head{SHA: tierFeatureSHA, Commits: []string{tierMainSHA, tierFeatureSHA}})
	assert.Equal(t, []string{"a.go", "b.css"}, names)
	assert.True(t, complete)
	_, complete = read(&testtrain.Head{SHA: tierFeatureSHA})
	assert.False(t, complete, "no commit is known")
}
