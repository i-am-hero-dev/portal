package web

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestStatusChips(t *testing.T) {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Status: projectmodel.StatusActive}
	statuses := []string{"hold", "review", "in_progress", "qa", "hold", "todo", "done"}
	tasks := make([]*taskmodel.Task, 0, len(statuses))
	for _, s := range statuses {
		tasks = append(tasks, &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Status: s})
	}
	snap := &gtd.Snapshot{Index: gtd.NewIndex(tasks, []*projectmodel.Project{p}, utc.Now())}
	labels := func(f gtd.Filter) (all []string, active string) {
		for _, c := range statusChips("/all", f, snap, nil) {
			all = append(all, c.Label)
			if c.Active {
				active = c.Label
			}
		}
		return all, active
	}
	want := []string{"any", "todo 1", "in progress 1", "review 1", "qa 1", "hold 2"}
	all, active := labels(gtd.Filter{View: gtd.ViewAll})
	assert.Equal(t, want, all)
	assert.Equal(t, "any", active)
	all, active = labels(gtd.Filter{View: gtd.ViewAll, Status: "hold"})
	assert.Equal(t, want, all, "the counts do not depend on the chosen status")
	assert.Equal(t, "hold 2", active)
	all, _ = labels(gtd.Filter{View: gtd.ViewHold})
	assert.Empty(t, all, "one status: nothing to choose")
	all, active = labels(gtd.Filter{View: gtd.ViewHold, Status: "gone"})
	assert.Equal(t, []string{"any", "gone 0", "hold 2"}, all, "an empty filter can be left")
	assert.Equal(t, "gone 0", active)
	assert.Equal(t, "/all?q=x&status=hold", chipHref("/all", gtd.Filter{Status: "hold", Search: "x"}))
}

// The status of a saved filter behaves like its tier: "any" clears it.
func TestPerspectiveFilter_Status(t *testing.T) {
	saved := gtd.Filter{View: "all", Status: "hold"}
	app := fiber.New()
	app.Get("/p", func(c fiber.Ctx) error { return c.JSON(perspectiveFilter(c, saved)) })
	got := func(url string) string {
		resp, err := app.Test(httptest.NewRequest("GET", url, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		var f struct{ Status string }
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&f))
		return f.Status
	}
	assert.Equal(t, "hold", got("/p"))
	assert.Equal(t, "", got("/p?status="))
	assert.Equal(t, "todo", got("/p?status=todo"))
	assert.Equal(t, "hold", got("/p?q=a"), "a search keeps the saved status")
	assert.Equal(t, "/perspectives/x?status=", chipHref("/perspectives/x", gtd.Filter{StatusExplicit: true}))
}

func TestViewPage_StatusWithNoTasksSaysFiltered(t *testing.T) {
	p := ViewPage{Path: "/all", Empty: "No open tasks.", StatusChips: []FilterChip{{Label: "any"}, {Label: "hold 0", Active: true}, {Label: "todo 2"}}}
	assert.True(t, p.filtered())
	assert.Equal(t, "/all", p.clearHref())
	p.PerspectiveID, p.Path = "x", "/perspectives/x"
	assert.Equal(t, "/perspectives/x?status=", p.clearHref())
	p.StatusChips[0].Active = true
	assert.False(t, p.filtered())
}
