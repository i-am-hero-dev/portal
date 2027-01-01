package github

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/prci/runsays"
)

const actionsApp = 15368

func TestCurrent(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	run := func(id int64, name, conclusion string, started int) CheckRunInfo {
		r := CheckRunInfo{ID: id, Name: name, Status: "completed", Conclusion: conclusion, StartedAt: at.Add(time.Duration(started) * time.Minute)}
		r.CompletedAt, r.App.ID = r.StartedAt.Add(time.Minute), actionsApp
		return r
	}
	slow := run(1, "build", "failure", 0)
	slow.CompletedAt = at.Add(time.Hour)
	stranger := run(9, "build", "success", 9)
	stranger.App.ID = 7
	going := run(9, "build", "", 9)
	going.Status = "in_progress"
	for name, tc := range map[string]struct {
		runs []CheckRunInfo
		want int64 // 0: no result
	}{
		"none":                       {nil, 0},
		"it passed":                  {[]CheckRunInfo{run(1, "build", "success", 0)}, 1},
		"another check":              {[]CheckRunInfo{run(1, "builds", "success", 0)}, 0},
		"cancelled":                  {[]CheckRunInfo{run(1, "build", "cancelled", 0)}, 0},
		"skipped":                    {[]CheckRunInfo{run(1, "build", "skipped", 0)}, 0},
		"timed out":                  {[]CheckRunInfo{run(1, "build", "timed_out", 0)}, 0},
		"cancelled after it passed":  {[]CheckRunInfo{run(2, "build", "cancelled", 5), run(1, "build", "success", 0)}, 1},
		"passed after it was":        {[]CheckRunInfo{run(1, "build", "cancelled", 0), run(2, "build", "success", 5)}, 2},
		"the older one ended last":   {[]CheckRunInfo{slow, run(2, "build", "success", 5)}, 2},
		"listed the other way round": {[]CheckRunInfo{run(2, "build", "success", 5), slow}, 2},
		"started at once":            {[]CheckRunInfo{run(3, "build", "failure", 0), run(2, "build", "success", 0)}, 3},
		"an app nobody trusts":       {[]CheckRunInfo{run(1, "build", "failure", 0), stranger}, 1},
		"the next one goes on":       {[]CheckRunInfo{run(1, "build", "failure", 0), going}, 1},
	} {
		got := PRCIAPI{}.current(tc.runs, "build")
		if tc.want == 0 {
			assert.Nil(t, got, name)
			continue
		}
		require.NotNil(t, got, name)
		assert.Equal(t, tc.want, got.RunID, name)
	}
}

func TestPRCIAPI_Result(t *testing.T) {
	b64, _ := testKey(t)
	var asked map[string]any
	base := fakeGitHub(t, keyOf(t, b64), &asked)
	defer base.Close()
	rules, conclusion := "label: ci\ncheck: build / all\n", "failure"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := strings.TrimPrefix(r.URL.Path, "/repos/acme/portal/"); {
		case path == "commits/"+mergeSHA+"/check-runs":
			assert.Equal(t, "build / all", r.URL.Query().Get("check_name"))
			assert.Equal(t, "all", r.URL.Query().Get("filter"))
			if r.URL.Query().Get("page") == "1" {
				skipped := strings.Repeat(`{"name":"build / all","status":"completed","conclusion":"skipped","app":{"id":15368}},`, MaxCheckRuns)
				_, _ = fmt.Fprintf(w, `{"check_runs":[%s]}`, strings.TrimSuffix(skipped, ","))
				return
			}
			_, _ = fmt.Fprintf(w, `{"check_runs":[{"id":5,"name":"build / all","status":"completed","conclusion":%q,"html_url":"https://github.com/acme/portal/runs/5","started_at":"2026-12-01T12:00:00Z","completed_at":"2026-12-01T12:07:00Z","app":{"id":15368}}]}`, conclusion)
		case path == "check-runs/5/annotations":
			_, _ = fmt.Fprintf(w, `[{"title":"iamhero: tested","message":"%s %s"},{"title":"iamhero: first failure","message":"TestExport\nwant 2"},{"title":"iamhero: test servers that did not start","message":"mongo"}]`, squashSHA, mergeSHA)
		case strings.HasPrefix(path, "contents/"):
			if rules == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = fmt.Fprintf(w, `{"type":"file","encoding":"base64","content":%q}`, base64.StdEncoding.EncodeToString([]byte(rules)))
		case r.URL.Path == "/repos/acme/portal":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case path == "git/ref/heads/main":
			_, _ = fmt.Fprintf(w, `{"object":{"sha":%q}}`, squashSHA)
		default: // the App JWT and token endpoints
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()
	api := PRCIAPI{App: mergeAPI(t, srv, b64).App}

	got, err := api.Result(t.Context(), "alice", "acme/portal", mergeSHA)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, 7*time.Minute, got.EndedAt.Sub(got.StartedAt))
	assert.Equal(t, []string{squashSHA, mergeSHA, "TestExport", "want 2"}, []string{got.Base, got.Tested, got.Failed, got.Error})
	assert.Equal(t, map[string]any{"contents": "read", "checks": "read"}, asked["permissions"])

	says, err := mergeRepo{app: api.App, owner: "acme", name: "portal"}.Says(t.Context(), 5)
	require.NoError(t, err)
	assert.Equal(t, runsays.Said{Base: squashSHA, Tested: mergeSHA, Failed: "TestExport", Error: "want 2", Missing: []string{"MongoDB"}}, says)

	conclusion = "success"
	got, err = api.Result(t.Context(), "alice", "acme/portal", mergeSHA)
	require.NoError(t, err)
	assert.Empty(t, got.Failed+got.Error, "a run that passed has no failed test, whatever it says")

	rules = ""
	got, err = api.Result(t.Context(), "alice", "acme/portal", mergeSHA)
	require.NoError(t, err)
	assert.Nil(t, got, "the repo names no check")

	_, err = api.Result(t.Context(), "mallory", "acme/portal", mergeSHA)
	require.ErrorIs(t, err, delivery.ErrNoAccess)
}
