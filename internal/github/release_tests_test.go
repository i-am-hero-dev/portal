package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
)

func TestReleaseTests(t *testing.T) {
	b64, key := testKey(t)
	var asked map[string]any
	base := fakeGitHub(t, key, &asked)
	t.Cleanup(base.Close)
	const flow = "/repos/acme/portal/actions/workflows/main-tests.yml"
	var calls []string
	created, dispatched := http.StatusCreated, http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent map[string]string
		switch r.Method + " " + r.URL.Path {
		case "GET " + flow + "/runs":
			if r.URL.Query().Get("event") == "workflow_dispatch" {
				_, _ = w.Write([]byte(`{"workflow_runs":[{"head_sha":"b","head_branch":"ci/b","event":"workflow_dispatch","status":"in_progress","conclusion":null}]}`))
				return
			}
			assert.Equal(t, productionSHA, r.URL.Query().Get("head_sha"))
			_, _ = w.Write([]byte(`{"workflow_runs":[{"head_sha":"a","event":"push","status":"completed","conclusion":"cancelled","updated_at":"2026-03-01T12:00:00Z"},{"head_sha":"a","event":"schedule","status":"queued","conclusion":null}]}`))
		case "POST /repos/acme/portal/git/refs":
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			calls = append(calls, "tag "+sent["ref"]+" at "+sent["sha"])
			w.WriteHeader(created)
			_, _ = w.Write([]byte(`{"message":"Reference already exists"}`))
		case "POST " + flow + "/dispatches":
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			calls = append(calls, "start at "+sent["ref"])
			w.WriteHeader(dispatched)
		case "DELETE /repos/acme/portal/git/refs/tags/ci/" + productionSHA:
			calls = append(calls, "remove")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"Reference does not exist"}`))
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	api, ctx, project := ReleaseAPI{App: c}, context.Background(), bson.NewObjectID()

	runs, err := api.TestRuns(ctx, "alice", project, "acme/portal", "main-tests.yml", productionSHA)
	require.NoError(t, err)
	assert.Equal(t, []release.TestRun{{SHA: "a", Status: "completed", Conclusion: "cancelled", EndedAt: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}, {SHA: "a", Nightly: true, Status: "queued"}, {SHA: "b", Ref: "ci/b", Dispatched: true, Status: "in_progress"}}, runs)
	assert.Equal(t, map[string]any{"actions": "read"}, asked["permissions"])

	start := func(tenantID, sha string) error {
		calls = nil
		return api.StartTests(ctx, tenantID, project, "acme/portal", "main-tests.yml", sha)
	}
	both := []string{"tag refs/tags/ci/" + productionSHA + " at " + productionSHA, "start at ci/" + productionSHA}
	require.NoError(t, start("alice", productionSHA))
	assert.Equal(t, both, calls)
	assert.Equal(t, map[string]any{"contents": "write", "workflows": "write", "actions": "write"}, asked["permissions"])
	created = http.StatusUnprocessableEntity
	require.NoError(t, start("alice", productionSHA), "the tag of a start that was cut off is there")
	assert.Equal(t, both, calls)
	dispatched = http.StatusForbidden
	err = start("alice", productionSHA)
	require.Error(t, err)
	require.NotErrorIs(t, err, release.ErrTestsUnsure, "GitHub said no")
	dispatched = http.StatusBadGateway
	require.ErrorIs(t, start("alice", productionSHA), release.ErrTestsUnsure)
	created = http.StatusForbidden
	require.Error(t, start("alice", productionSHA))
	assert.Len(t, calls, 1, "without the tag nothing is started")
	require.ErrorIs(t, start("bob", productionSHA), ErrAppNoAccess)
	require.Error(t, start("alice", "abc"), "not a full commit")
	assert.Empty(t, calls)

	require.NoError(t, api.RemoveTestsTag(ctx, "alice", project, "acme/portal", productionSHA), "it is gone already")
	assert.Equal(t, []string{"remove"}, calls)
}
