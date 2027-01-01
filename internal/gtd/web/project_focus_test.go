package web

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
)

// plainTasks adds the subtask counts every list page asks for.
type plainTasks struct{ fakeTasks }

func (plainTasks) SubtaskCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	return nil, nil
}

// fakeProjectsByID adds the lookup the project page does.
type fakeProjectsByID struct{ fakeProjects }

func (f fakeProjectsByID) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	for _, p := range f.projects {
		if p.ID.Hex() == id {
			return p, nil
		}
	}
	return nil, assert.AnError
}

// A project page shows the project's tasks whatever the owner's focus is,
// and says so in the focus bar; the GTD views keep following the focus.
func TestProjectPage_IgnoresFocusAndSaysSo(t *testing.T) {
	hero := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero", Area: "GARAGE"}
	pada := &projectmodel.Project{ID: bson.NewObjectID(), Key: "ACME", Name: "Acme", Area: "acme"}
	tasks := plainTasks{fakeTasks{tasks: []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: hero.ID, Key: "HERO-1", Title: "hero task", Status: "todo"},
		{ID: bson.NewObjectID(), ProjectID: pada.ID, Key: "ACME-1", Title: "acme task", Status: "todo"},
	}}}
	projects := fakeProjectsByID{fakeProjects{projects: []*projectmodel.Project{hero, pada}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{}, tasks, zap.NewNop())
	require.NoError(t, err)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		// The owner's focus, as the auth middleware sets it (different case
		// from the stored area on purpose).
		c.SetContext(areascope.WithFocus(c.Context(), "Garage"))
		return c.Next()
	})
	New(g, tasks, projects, in, nil, zap.NewNop()).RegisterRoutes(app)

	get := func(path string) string {
		resp, err := app.Test(httptest.NewRequest("GET", path, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(b)
	}

	out := get("/all?project=" + pada.ID.Hex())
	assert.Contains(t, out, "acme task", "the project's own task list is not filtered by the focus")
	assert.Contains(t, out, `href="/all?project=`+pada.ID.Hex()+`"`, "the key crumb lists the project's tasks")
	assert.Contains(t, out, `href="/projects/`+pada.ID.Hex()+`" class="t-crumb-prj"`, "the glyph opens the project page")
	assert.Contains(t, out, "ACME is outside the focus Garage")
	assert.Contains(t, out, "SHOW ALL")

	out = get("/all?project=" + hero.ID.Hex())
	assert.Contains(t, out, "hero task")
	assert.NotContains(t, out, "is outside the focus", "a project inside the focus gets the plain bar")

	out = get("/next")
	assert.Contains(t, out, "hero task")
	assert.NotContains(t, out, "acme task", "GTD views keep filtering by focus")
}
