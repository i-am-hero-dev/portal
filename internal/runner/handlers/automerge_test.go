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
	"iamhero.dev/pkg/tenant"
)

// The auto-merge opt-in is off until the box is ticked, takes only
// "on", shows on the saved row, and a row with only that flag is a row.
func TestRunDefaults_AutoMergeOptInIsOffByDefaultValidatedAndSaved(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}
	judged := 0 // how often the open pull requests were asked about
	e, _, _, defaults := defaultsEnv(t, "alice", oneProject(t, proj), func(_ *handlers.Handler, d *service.RunDefaults) {
		d.OnAutoMerge(func(ctx context.Context, id bson.ObjectID) {
			require.Equal(t, "alice", tenant.Get(ctx))
			require.Equal(t, proj.ID, id)
			judged++
		})
	})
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

	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "automerge": {"yes please"}}, "alice"))
	require.Contains(t, page, "unknown value for auto-merge")
	require.False(t, on(), "a refused value turns nothing on")

	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "automerge": {"on"}}, "alice"))
	require.Contains(t, page, "Run defaults saved.")
	require.Contains(t, page, "auto-merge on")
	require.True(t, on())
	require.Equal(t, 1, judged)

	// Reviewing every hand-over is a box of its own.
	row := func() bool {
		d, err := defaults.ForProject(ctx, proj.ID)
		require.NoError(t, err)
		return d != nil && d.ReviewEvery
	}
	require.False(t, row(), "off by default")
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "review_every": {"1"}}, "alice"))
	require.Contains(t, page, "unknown value for reviews")
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "review_every": {"on"}}, "alice"))
	require.Contains(t, page, "reviews every hand-over")
	require.True(t, row())
	require.False(t, on())

	// A save that is refused keeps the boxes as they were ticked.
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}, "review_every": {"on"}, "automerge": {"on"}, "approvals": {"perhaps Bash"}}, "alice"))
	require.Contains(t, page, "Nothing was saved")
	require.Regexp(t, `name="review_every"[^>]*checked`, page)
	require.Regexp(t, `name="automerge"[^>]*checked`, page)

	// Saving again without the box turns it off, and with nothing else set the row goes.
	_, page = e.do(t, pageReq("/settings/runners/defaults", url.Values{"project": {"HERO"}}, "alice"))
	require.NotContains(t, page, "auto-merge on")
	require.False(t, on())
	require.Equal(t, 1, judged, "only a save with it on asks")
}
