package web

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

func tagsApp(t *testing.T, svc *taskmocks.Service) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "t1"))
		return c.Next()
	})
	(&Handler{tasks: svc}).registerTagsRowRoutes(app)
	return app
}

func do(t *testing.T, app *fiber.App, method, path, form string) (code int, body, trigger string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form))
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b), resp.Header.Get("HX-Trigger")
}

// The row shows each tag as one token ("repo:x", no space around the colon),
// links the key to the open-task list, and removes exactly that key:value.
func TestTagsRow_ShowsChipsAndRemoveURLs(t *testing.T) {
	id := bson.NewObjectID()
	svc := taskmocks.NewService(t)
	svc.On("GetByID", mock.Anything, id.Hex()).Return(&taskmodel.Task{ID: id, Tags: []taskmodel.TagPair{
		{Key: "home"}, {Key: "repo", Value: "alice/portal"}, {Key: "errands/hardware", Value: "a&b"},
	}}, nil)
	code, out, _ := do(t, tagsApp(t, svc), "GET", "/tasks/"+id.Hex()+"/tags", "")
	require.Equal(t, 200, code)
	assert.Contains(t, out, ">repo:alice/portal</a>")
	assert.NotContains(t, out, "repo :")
	assert.Contains(t, out, `href="/next?tag=repo%3Aalice%2Fportal"`)
	assert.Contains(t, out, `hx-delete="/tasks/`+id.Hex()+`/tags/repo?value=alice%2Fportal"`)
	assert.Contains(t, out, `hx-delete="/tasks/`+id.Hex()+`/tags/errands/hardware?value=a%26b"`)
	assert.Contains(t, out, `hx-delete="/tasks/`+id.Hex()+`/tags/home"`)
	assert.Contains(t, out, `aria-label="Remove tag home"`)
	assert.Contains(t, out, `id="help-tags"`, "the row has its help sheet")
}

// Tags are written by agents too: hostile text must not come out as markup.
func TestTagsRow_EscapesHostileTags(t *testing.T) {
	id := bson.NewObjectID()
	svc := taskmocks.NewService(t)
	svc.On("GetByID", mock.Anything, id.Hex()).Return(&taskmodel.Task{ID: id, Tags: []taskmodel.TagPair{
		{Key: "x", Value: `<img src=x onerror=alert(1)>`}, {Key: "y", Value: `"><script>alert(1)</script>`}, {Key: "z", Value: "javascript:alert(1)"},
	}}, nil)
	_, out, _ := do(t, tagsApp(t, svc), "GET", "/tasks/"+id.Hex()+"/tags", "")
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, "<script>alert")
	assert.Contains(t, out, "&lt;img src=x onerror=alert(1)&gt;")
	assert.NotContains(t, out, `href="javascript:`)
}

// Adding splits "key:value" at the first colon and returns the row with the
// new chip, telling the page that counts and the log moved.
func TestTagsRow_AddSplitsAtFirstColon(t *testing.T) {
	id := bson.NewObjectID()
	svc := taskmocks.NewService(t)
	svc.On("SetTag", mock.Anything, id.Hex(), "pipeline", "review@v1").Return(&taskmodel.Task{ID: id, Tags: []taskmodel.TagPair{{Key: "pipeline", Value: "review@v1"}}}, nil)
	code, out, trig := do(t, tagsApp(t, svc), "POST", "/tasks/"+id.Hex()+"/tags", "tag=pipeline%3Areview%40v1")
	require.Equal(t, 200, code)
	assert.Contains(t, out, ">pipeline:review@v1</a>")
	assert.Equal(t, "gtd-changed", trig)
}

// A rejected tag is an error response (the page shows it above the field),
// not a row that looks as if the tag was saved.
func TestTagsRow_AddRejectedIsAnError(t *testing.T) {
	id := bson.NewObjectID()
	svc := taskmocks.NewService(t)
	svc.On("SetTag", mock.Anything, id.Hex(), "Bad Key!", "").Return(nil, assert.AnError)
	code, out, trig := do(t, tagsApp(t, svc), "POST", "/tasks/"+id.Hex()+"/tags", "tag=Bad+Key%21")
	assert.GreaterOrEqual(t, code, 400)
	assert.NotContains(t, out, `id="task-tags"`)
	assert.Empty(t, trig)
}

// Removing passes "key:value" for a value and the bare key otherwise, with a
// nested key's slashes intact.
func TestTagsRow_Remove(t *testing.T) {
	id := bson.NewObjectID()
	svc := taskmocks.NewService(t)
	svc.On("RemoveTag", mock.Anything, id.Hex(), "errands/hardware:a&b").Return(&taskmodel.Task{ID: id}, nil)
	svc.On("RemoveTag", mock.Anything, id.Hex(), "home").Return(&taskmodel.Task{ID: id}, nil)
	app := tagsApp(t, svc)
	code, _, trig := do(t, app, "DELETE", "/tasks/"+id.Hex()+"/tags/errands/hardware?value=a%26b", "")
	require.Equal(t, 200, code)
	assert.Equal(t, "gtd-changed", trig)
	code, _, _ = do(t, app, "DELETE", "/tasks/"+id.Hex()+"/tags/home", "")
	require.Equal(t, 200, code)
}
