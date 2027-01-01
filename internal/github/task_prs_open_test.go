package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/taskpr"
	"iamhero.dev/pkg/errx"
)

// pullsRepo is acme/portal at GitHub with the branch of a task.
type pullsRepo struct {
	pushed, loses bool             // loses: the answer to the next opening does not arrive
	open          []map[string]any // the open pull requests of the branch
	made          int              // how many GitHub made
}

func pullBy(login, body string) map[string]any {
	return map[string]any{
		"number": 7, "html_url": "https://github.com/acme/portal/pull/7", "body": body, "user": map[string]any{"login": login},
		"head": map[string]any{"ref": "task/DEMO-1", "sha": tierFeatureSHA, "repo": map[string]any{"full_name": "acme/portal"}},
		"base": map[string]any{"ref": "main"},
	}
}

func (p *pullsRepo) serve(t *testing.T) TaskPRs {
	t.Helper()
	b64, _ := testKey(t)
	base := fakeGitHub(t, keyOf(t, b64), &map[string]any{})
	t.Cleanup(base.Close)
	answer := func(w http.ResponseWriter, status int, v any) {
		w.WriteHeader(status)
		assert.NoError(t, json.NewEncoder(w).Encode(v))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /app":
			answer(w, http.StatusOK, map[string]any{"slug": "iamhero"})
		case "GET /repos/acme/portal":
			answer(w, http.StatusOK, map[string]any{"default_branch": "main"})
		case "GET /repos/acme/portal/git/ref/heads/main":
			answer(w, http.StatusOK, map[string]any{"object": map[string]any{"sha": tierMainSHA}})
		case "GET /repos/acme/portal/git/ref/heads/task/DEMO-1":
			if !p.pushed {
				answer(w, http.StatusNotFound, map[string]any{"message": "Not Found"})
				return
			}
			answer(w, http.StatusOK, map[string]any{"object": map[string]any{"sha": tierFeatureSHA}})
		case "GET /repos/acme/portal/pulls":
			answer(w, http.StatusOK, p.open)
		case "POST /repos/acme/portal/pulls":
			if len(p.open) > 0 {
				answer(w, http.StatusUnprocessableEntity, map[string]any{"message": "Validation Failed"})
				return
			}
			var in struct{ Body string }
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&in))
			p.open, p.made = []map[string]any{pullBy("iamhero[bot]", in.Body)}, p.made+1
			if p.loses {
				answer(w, http.StatusBadGateway, map[string]any{})
				return
			}
			answer(w, http.StatusCreated, p.open[0])
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	return TaskPRs{App: c}
}

func openDraft(t *testing.T, g TaskPRs) (taskpr.Opened, error) {
	t.Helper()
	const mark = "<!-- iamhero:task:1 -->"
	return g.Open(t.Context(), &ghinstall.Use{TenantID: "alice"}, "acme/portal", &taskpr.Draft{Branch: "task/DEMO-1", Title: "count the rows", Body: "text\n" + mark, Mark: mark})
}

func TestTaskPRsOpen_TheBranchIsPushedFirst(t *testing.T) {
	p := &pullsRepo{}
	g := p.serve(t)
	_, err := openDraft(t, g)
	require.Equal(t, http.StatusUnprocessableEntity, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "acme/portal has no branch task/DEMO-1: push it first")
	p.pushed = true
	got, err := openDraft(t, g)
	require.NoError(t, err)
	assert.Equal(t, taskpr.Opened{Number: 7, URL: "https://github.com/acme/portal/pull/7", HeadSHA: tierFeatureSHA, Base: "main"}, got)
}

// What its text says does not make a pull request iamhero's own: anybody can copy the mark.
func TestTaskPRsOpen_OneByHandIsNotTakenOver(t *testing.T) {
	p := &pullsRepo{pushed: true, open: []map[string]any{pullBy("alice", "<!-- iamhero:task:1 -->")}}
	_, err := openDraft(t, p.serve(t))
	require.Equal(t, http.StatusConflict, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "iamhero did not open it")
	assert.Zero(t, p.made)
}

// GitHub opened it and the answer was lost: every later call finds it, none opens a second.
func TestTaskPRsOpen_AfterALostAnswer(t *testing.T) {
	p := &pullsRepo{pushed: true, loses: true}
	g := p.serve(t)
	_, err := openDraft(t, g)
	require.Error(t, err)
	for range 3 {
		got, err := openDraft(t, g)
		require.NoError(t, err)
		assert.True(t, got.Existed)
		assert.Equal(t, 7, got.Number)
	}
	assert.Equal(t, 1, p.made)
}
