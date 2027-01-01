package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
)

// comparing opens a repo whose comparisons answer by "base...head", and its files by "git/blobs/<id>".
func comparing(t *testing.T, answers map[string]func(w http.ResponseWriter)) secscan.Repo {
	t.Helper()
	b64, _ := testKey(t)
	base := branchServer(t, b64, 2, &map[string]any{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pair, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/portal/compare/")
		if strings.Contains(r.URL.Path, "/git/blobs/") {
			pair, ok = strings.TrimPrefix(r.URL.Path, "/repos/acme/portal/"), true
		}
		if ok {
			if answers[pair] == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			answers[pair](w)
			return
		}
		base.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	app, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	app.APIURL = srv.URL
	repo, err := ScanAPI{App: app}.OpenScan(context.Background(), "alice", bson.NewObjectID(), "acme/portal")
	require.NoError(t, err)
	return repo
}

func says(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { _, _ = w.Write([]byte(body)) }
}

// GitHub answers for a commit that no branch has any more, as long as it was not cleaned up.
func TestScanAPI_StandsOnlyInTheBranch(t *testing.T) {
	one := strings.Repeat("1", 40)
	for status, want := range map[string]bool{"ahead": true, "identical": true, "behind": false, "diverged": false, "": false} {
		repo := comparing(t, map[string]func(http.ResponseWriter){one + "..." + tierMainSHA: says(`{"status":"` + status + `"}`)})
		got, err := repo.Stands(context.Background(), one)
		require.NoError(t, err)
		assert.Equal(t, want, got, status)
	}
	repo := comparing(t, nil)
	got, err := repo.Stands(context.Background(), one)
	require.NoError(t, err)
	assert.False(t, got, "gone")
	got, err = repo.Stands(context.Background(), tierMainSHA)
	require.NoError(t, err)
	assert.True(t, got, "it is the head")

	repo = comparing(t, map[string]func(http.ResponseWriter){one + "..." + tierMainSHA: func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }})
	_, err = repo.Stands(context.Background(), one)
	require.Error(t, err, "not known is not no")
}

func TestScanAPI_AMergeAgainstItsOtherParent(t *testing.T) {
	one, two, three, four := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40), strings.Repeat("4", 40)
	many, err := json.Marshal(map[string]any{"status": "ahead", "files": make([]patchedFile, MaxCommitFiles)})
	require.NoError(t, err)
	repo := comparing(t, map[string]func(http.ResponseWriter){
		one + "..." + four:   says(`{"status":"ahead","files":[{"filename":"a.go","patch":"@@ -0,0 +1 @@\n+x","additions":1},{"filename":"b.go","previous_filename":"b.txt","sha":"0b","status":"renamed"}]}`),
		two + "..." + four:   says(string(many)),
		three + "..." + four: says(`{"status":"diverged"}`),
	})
	c, err := repo.Against(context.Background(), one, four)
	require.NoError(t, err)
	assert.Equal(t, &secscan.Commit{All: true, Files: []secscan.File{{Path: "a.go", Patch: "@@ -0,0 +1 @@\n+x", Added: 1}, {Path: "b.go", Was: "b.txt", Blob: "0b"}}}, c)
	c, err = repo.Against(context.Background(), two, four)
	require.NoError(t, err)
	assert.False(t, c.All, "GitHub may have more files")
	for _, parent := range []string{three, strings.Repeat("5", 40)} {
		_, err = repo.Against(context.Background(), parent, four)
		require.ErrorIs(t, err, secscan.ErrUnreadable, "no parent, or gone")
	}
	_, err = repo.Against(context.Background(), "main", four)
	require.Error(t, err)
}

func TestScanAPI_TheTextOfAFile(t *testing.T) {
	blob := strings.Repeat("b", 40)
	at := "git/blobs/" + blob
	read := func(answer func(http.ResponseWriter)) (string, error) {
		return comparing(t, map[string]func(http.ResponseWriter){at: answer}).Text(context.Background(), blob)
	}
	got, err := read(says(`{"encoding":"base64","content":"eA\np5\n","size":3}`))
	require.NoError(t, err)
	assert.Equal(t, "x\ny", got)

	for name, c := range map[string]struct {
		answer func(http.ResponseWriter)
		never  bool
	}{
		"gone, or a submodule": {nil, true},
		"over 100 MB": {func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusForbidden)
			says(`{"errors":[{"code":"too_large"}]}`)(w)
		}, true},
		"over the limit here": {says(strings.Repeat(" ", blobAnswer+1)), true},
		"an error":            {func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }, false},
		"a part":              {says(`{"encoding":"base64","content":"eAp5","size":4}`), false},
	} {
		_, err = read(c.answer)
		require.Error(t, err, name)
		assert.Equal(t, c.never, errors.Is(err, secscan.ErrUnreadable), name)
	}
	_, err = read(func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusForbidden)
	})
	var limit *RateLimitError
	require.ErrorAs(t, err, &limit)
	_, err = comparing(t, nil).Text(context.Background(), "../commits")
	require.ErrorIs(t, err, secscan.ErrUnreadable)
}
