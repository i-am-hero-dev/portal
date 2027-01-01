package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/publish"
	taskmodel "iamhero.dev/internal/task/model"
)

// publishHub is a GitHub with the repo of the check and the library.
type publishHub struct {
	runs, tagged string
	tagCode      int
	release      int
	calls        []string
	inputs       map[string]string
}

func (h *publishHub) serve(t *testing.T) PublishAPI {
	t.Helper()
	b64, key := testKey(t)
	var asked map[string]any
	base := fakeGitHub(t, key, &asked)
	t.Cleanup(base.Close)
	const flow = "/repos/acme/portal/actions/workflows/check.yml"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/acme/portal":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case "GET " + flow + "/runs":
			assert.Equal(t, "main", r.URL.Query().Get("branch"))
			_, _ = w.Write([]byte(`{"workflow_runs":[` + h.runs + `]}`))
		case "POST " + flow + "/dispatches":
			var sent struct {
				Ref    string            `json:"ref"`
				Inputs map[string]string `json:"inputs"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			h.calls, h.inputs = append(h.calls, "check at "+sent.Ref), sent.Inputs
			w.WriteHeader(http.StatusNoContent)
		case "POST /repos/acme/portal/git/refs":
			var sent map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			h.calls = append(h.calls, sent["ref"]+" at "+sent["sha"])
			w.WriteHeader(h.tagCode)
			_, _ = w.Write([]byte(`{"message":"Reference already exists"}`))
		case "GET /repos/acme/portal/commits/refs/tags/v1.2.0":
			_, _ = w.Write([]byte(`{"sha":"` + h.tagged + `"}`))
		case "GET /repos/acme/portal/releases/tags/v1.2.0":
			w.WriteHeader(h.release)
			_, _ = w.Write([]byte(`{"draft":false}`))
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	return PublishAPI{App: c}
}

func TestPublish_Check(t *testing.T) {
	ctx, use := context.Background(), publish.Where{TenantID: "alice", ProjectID: bson.NewObjectID()}
	lib := publish.Library{Repo: "acme/portal", CheckRepo: "acme/portal", Workflow: "check.yml"}
	c := &publish.Check{Ask: "DEMO-1 Q2", Version: "v1.2.0", SHA: productionSHA, ID: "yes-2"}
	h := &publishHub{}
	api := h.serve(t)
	run := func(title, branch, event, status, conclusion string) string {
		return `{"display_title":"` + title + `","head_branch":"` + branch + `","event":"` + event + `","status":"` + status + `","conclusion":"` + conclusion + `","html_url":"https://github.com/r"}`
	}

	require.NoError(t, api.StartCheck(ctx, use, lib, c))
	assert.Equal(t, []string{"check at main"}, h.calls)
	assert.Equal(t, map[string]string{"ask": "DEMO-1 Q2", "version": "v1.2.0", "commit": productionSHA, "id": "yes-2"}, h.inputs)

	// None of these has checked this commit with the check of main.
	h.runs = run("DEMO-1 Q2 v1.2.0 "+productionSHA+" yes-2 x", "main", "workflow_dispatch", "completed", "success") + "," +
		run(c.Title(), "soft", "workflow_dispatch", "completed", "success") + "," + run(c.Title(), "main", "push", "completed", "success")
	got, err := api.CheckRun(ctx, use, lib, c)
	require.NoError(t, err)
	assert.Nil(t, got)

	// Neither counts a green run of the same commit that this yes did not start: by
	// hand seconds before it, or for an earlier yes. It does not stop ours either.
	by := func(id string) string {
		other := *c
		other.ID = id
		return run(other.Title(), "main", "workflow_dispatch", "completed", "success")
	}
	h.runs = by("by-hand") + "," + by("yes-1") + "," + run("DEMO-1 Q2 v1.2.0 "+productionSHA, "main", "workflow_dispatch", "completed", "success")
	got, err = api.CheckRun(ctx, use, lib, c)
	require.NoError(t, err)
	assert.Nil(t, got)
	require.NoError(t, api.StartCheck(ctx, use, lib, c))
	assert.Len(t, h.calls, 2)

	h.runs = run(c.Title(), "main", "workflow_dispatch", "completed", "failure") + "," + run(c.Title(), "main", "workflow_dispatch", "completed", "success")
	got, err = api.CheckRun(ctx, use, lib, c)
	require.NoError(t, err)
	assert.Equal(t, &publish.Run{Done: true, URL: "https://github.com/r"}, got, "the newest one counts")
	require.NoError(t, api.StartCheck(ctx, use, lib, c))
	assert.Len(t, h.calls, 2, "a check that ran is not started again")

	_, err = api.CheckRun(ctx, publish.Where{TenantID: "mallory"}, lib, c)
	assert.Error(t, err, "the App of another account")
}

func TestPublish_TagAndRelease(t *testing.T) {
	ctx, use := context.Background(), publish.Where{TenantID: "alice", ProjectID: bson.NewObjectID()}
	v := &taskmodel.Publish{Repo: "acme/portal", Version: "v1.2.0", SHA: productionSHA}
	h := &publishHub{tagCode: http.StatusCreated, release: http.StatusNotFound}
	api := h.serve(t)
	require.NoError(t, api.TagVersion(ctx, use, v))
	assert.Equal(t, []string{"refs/tags/v1.2.0 at " + productionSHA}, h.calls)

	h.tagCode, h.tagged = http.StatusUnprocessableEntity, productionSHA
	require.NoError(t, api.TagVersion(ctx, use, v), "ours, the answer was lost")
	h.tagged = "f" + productionSHA[1:]
	assert.ErrorContains(t, api.TagVersion(ctx, use, v), "on another commit")

	out, err := api.Published(ctx, use, v)
	require.NoError(t, err)
	assert.False(t, out)
	h.release = http.StatusOK
	out, err = api.Published(ctx, use, v)
	require.NoError(t, err)
	assert.True(t, out)
}
