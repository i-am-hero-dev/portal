package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/pkg/utc"
)

func TestRerunJob(t *testing.T) {
	for name, tc := range map[string]struct {
		run    string // as GitHub shows the run of the job, which is of its first attempt
		answer int
		want   error
		posted int    // the job, 0 = none
		listed string // the start of the job in the newest attempt
	}{
		"runs again":                {`{"status":"completed","run_attempt":1}`, http.StatusCreated, nil, 7, ""},
		"the run goes on":           {`{"status":"in_progress","run_attempt":1}`, http.StatusCreated, automerge.ErrRerunNotAsked, 0, ""},
		"was run again":             {`{"status":"in_progress","run_attempt":2}`, http.StatusCreated, nil, 0, "2026-12-01T13:00:00Z"},
		"another job was run again": {`{"status":"completed","run_attempt":2}`, http.StatusCreated, nil, 9, "2026-12-01T12:00:00Z"},
		"another job still runs":    {`{"status":"in_progress","run_attempt":2}`, http.StatusCreated, automerge.ErrRerunNotAsked, 0, "2026-12-01T12:00:00Z"},
		"refused":                   {`{"status":"completed","run_attempt":1}`, http.StatusForbidden, automerge.ErrRerunRefused, 7, ""},
		"the run cannot be read":    {`no json`, http.StatusCreated, automerge.ErrRerunNotAsked, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b64, key := testKey(t)
			var asked map[string]any
			base := fakeGitHub(t, key, &asked)
			defer base.Close()
			posted := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /repos/acme/portal/actions/jobs/7":
					_, _ = w.Write([]byte(`{"id":7,"name":"build","run_id":3,"run_attempt":1,"started_at":"2026-12-01T12:00:00Z"}`))
				case "GET /repos/acme/portal/actions/runs/3":
					_, _ = w.Write([]byte(tc.run))
				case "GET /repos/acme/portal/actions/runs/3/jobs":
					_, _ = w.Write([]byte(`{"jobs":[{"id":8,"name":"lint"},{"id":9,"name":"build","started_at":"` + tc.listed + `"}]}`))
				case "POST /repos/acme/portal/actions/jobs/7/rerun", "POST /repos/acme/portal/actions/jobs/9/rerun":
					posted, _ = strconv.Atoi(strings.Split(r.URL.Path, "/")[6])
					w.WriteHeader(tc.answer)
					_, _ = w.Write([]byte(`{}`))
				default:
					base.Config.Handler.ServeHTTP(w, r)
				}
			}))
			defer srv.Close()
			c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
			require.NoError(t, err)
			c.APIURL = srv.URL
			repo, err := MergeAPI{App: c}.Open(context.Background(), "alice", bson.NewObjectID(), "acme/portal")
			require.NoError(t, err)
			require.ErrorIs(t, repo.RerunJob(context.Background(), 7), tc.want)
			assert.Equal(t, tc.posted, posted)
			assert.Equal(t, map[string]any{"actions": "write"}, asked["permissions"])
		})
	}
}

func TestWorkflowRuns(t *testing.T) {
	const sha = "0123456789012345678901234567890123456789"
	for name, tc := range map[string]struct {
		body string
		want []automerge.WorkflowRun
		err  string
	}{
		"two workflows": {
			`{"total_count":2,"workflow_runs":[{"id":9,"workflow_id":5,"check_suite_id":7,"path":".github/workflows/ci.yml@refs/heads/topic","created_at":"2026-12-01T10:00:00Z","run_attempt":2,"event":"pull_request","status":"completed","conclusion":"failure","pull_requests":[{"number":7,"id":70}]},{"id":8,"workflow_id":6,"check_suite_id":3,"run_attempt":1,"event":"push","status":"queued","conclusion":null}]}`,
			[]automerge.WorkflowRun{{ID: 9, Workflow: 5, Path: ".github/workflows/ci.yml", CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Suite: 7, Attempt: 2, Event: "pull_request", Status: "completed", Conclusion: "failure", PullRequests: []automerge.PRNumber{{Number: 7}}}, {ID: 8, Workflow: 6, Suite: 3, Attempt: 1, Event: "push", Status: "queued"}}, "",
		},
		"more than one page": {`{"total_count":101,"workflow_runs":[]}`, nil, "101 runs"},
	} {
		t.Run(name, func(t *testing.T) {
			b64, key := testKey(t)
			var asked map[string]any
			base := fakeGitHub(t, key, &asked)
			defer base.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/repos/acme/portal/actions/runs" {
					base.Config.Handler.ServeHTTP(w, r)
					return
				}
				assert.Equal(t, sha, r.URL.Query().Get("head_sha"))
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
			require.NoError(t, err)
			c.APIURL = srv.URL
			repo, err := MergeAPI{App: c}.Open(context.Background(), "alice", bson.NewObjectID(), "acme/portal")
			require.NoError(t, err)
			runs, err := repo.WorkflowRuns(context.Background(), sha)
			assert.Equal(t, tc.want, runs)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"actions": "read"}, asked["permissions"])
			_, err = repo.WorkflowRuns(context.Background(), "main")
			require.Error(t, err)
		})
	}
}

func TestWorkflowFile(t *testing.T) {
	listed := `[{"type":"file","path":".github/workflows/ci.yml"},{"type":"file","path":".github/workflows/README.md"},{"type":"dir","path":".github/workflows/old.yml"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/portal":
			_, _ = w.Write([]byte(`{"default_branch":"trunk"}`))
		case "/repos/acme/portal/git/ref/heads/trunk":
			_, _ = w.Write([]byte(`{"object":{"sha":"` + mergeSHA + `"}}`))
		case "/repos/acme/portal/contents/.github/workflows":
			assert.Equal(t, mergeSHA, r.URL.Query().Get("ref"))
			if listed == "" {
				w.WriteHeader(http.StatusNotFound)
			}
			_, _ = w.Write([]byte(listed))
		case "/repos/acme/portal/contents/.github/workflows/ci#main.yml":
			_, _ = w.Write([]byte(`{"type":"file","encoding":"base64","size":2,"content":"b24="}`))
		case "/repos/acme/portal/contents/.github/workflows/large.yml":
			_, _ = w.Write([]byte(`{"type":"file","encoding":"none","size":2000000,"content":""}`))
		case "/repos/acme/portal/contents/.github/workflows/ci.yml":
			if r.URL.Query().Get("ref") != mergeSHA {
				_, _ = w.Write([]byte(`{"type":"file","encoding":"base64","size":11,"content":"YXQgdGhlIGhlYWQ="}`))
				return
			}
			_, _ = w.Write([]byte(`{"type":"file","encoding":"base64","size":2,"content":"b24="}`))
		case "/repos/acme/portal/contents/.github/workflows/broken.yml":
			w.WriteHeader(http.StatusBadGateway)
		case "/repos/acme/portal/contents/.github/workflows/gone.yml":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("asked for %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	repo := mergeRepo{app: &AppClient{APIURL: srv.URL, http: srv.Client(), now: utc.Now}, token: "t", owner: "acme", name: "portal"}
	files, err := repo.Workflows(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{".github/workflows/ci.yml": []byte("on")}, files)
	for _, none := range []string{"", ".github/workflows/", ".github/workflows/gone.yml", ".github/workflows/../x.yml", ".github/workflows/a/b.yml", "dynamic/pages/pages-build-deployment"} {
		body, err := repo.WorkflowFile(context.Background(), none, mergeSHA)
		require.NoError(t, err, none)
		assert.Nil(t, body, none)
	}
	_, err = repo.WorkflowFile(context.Background(), ".github/workflows/broken.yml", mergeSHA)
	require.Error(t, err)
	listed = `[{"type":"file","path":".github/workflows/ci.yml"},{"type":"file","path":".github/workflows/broken.yml"}]`
	_, err = repo.Workflows(context.Background())
	require.ErrorContains(t, err, "broken.yml", "not known to be no workflow of a label")
	listed = `[{"type":"file","path":".github/workflows/large.yml"}]`
	_, err = repo.Workflows(context.Background())
	require.ErrorContains(t, err, "large.yml")
	listed = `[{"type":"file","path":".github/workflows/ci#main.yml"}]`
	files, err = repo.Workflows(context.Background())
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{".github/workflows/ci#main.yml": []byte("on")}, files)
	listed = ""
	files, err = repo.Workflows(context.Background())
	require.NoError(t, err)
	assert.Empty(t, files)
	body, err := repo.WorkflowFile(context.Background(), ".github/workflows/ci.yml", strings.Repeat("e", 40))
	require.NoError(t, err)
	assert.Equal(t, "at the head", string(body))
}
