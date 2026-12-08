//go:build integration

package handlers_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/tenant"
)

// HERO-171: the auto-merge opt-in is off until the box is ticked, takes only
// "on", shows on the saved row, and a row with only that flag is a row.
func TestRunDefaults_AutoMergeOptInIsOffByDefaultValidatedAndSaved(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	var tasks *fakeTasks
	var e *env
	var defaults *service.RunDefaults
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		st := storage.NewDefaultStorage(lastSession)
		require.NoError(t, st.EnsureIndexes(context.Background()))
		defaults = service.NewRunDefaults(st, oneProject{proj}, taskLookup{&tasks}, runnerList{&e})
		h.SetRunDefaults(defaults)
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tasks = runEnv(t)
	ctx := tenant.Set(context.Background(), "alice")
	on := func() bool {
		v, err := defaults.AutoMergeEnabled(ctx, proj.ID)
		require.NoError(t, err)
		return v
	}
	require.False(t, on(), "no row: off")

	_, page := e.do(t, formReq(http.MethodGet, "/settings/runners", nil, "alice"))
	require.Contains(t, page, `name="automerge"`)
	require.NotRegexp(t, `name="automerge"[^>]*checked`, page, "the box starts unticked")

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "automerge": {"yes please"}}, "alice"))
	require.Contains(t, page, "unknown value for auto-merge")
	require.False(t, on(), "a refused value turns nothing on")

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}, "automerge": {"on"}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "auto-merge on")
	require.True(t, on())

	// Saving again without the box turns it off, and with nothing else set the row goes.
	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/defaults", url.Values{"project": {"HERO"}}, "alice"))
	require.NotContains(t, page, "auto-merge on")
	require.False(t, on())
}
