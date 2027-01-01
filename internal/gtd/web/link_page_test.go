package web

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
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
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// linkTasks adds the two reads a list page makes besides the working set.
type linkTasks struct{ fakeTasks }

func (linkTasks) SubtaskCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	return nil, nil
}

func (linkTasks) ProjectStepCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	return nil, nil
}

// fakeLinks returns fixed tasks for the one key it knows.
type fakeLinks struct {
	key   string
	tasks []*taskmodel.Task
	asked []string
}

func (f *fakeLinks) ListByLink(_ context.Context, key string) ([]*taskmodel.Task, error) {
	f.asked = append(f.asked, key)
	if key != f.key {
		return nil, nil
	}
	return f.tasks, nil
}

func (f *fakeLinks) ListByFiledPoints(context.Context, []string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (f *fakeLinks) CountByLinks(context.Context, []string) (map[string]int, error) { return nil, nil }

func (f *fakeLinks) ChecksOf(context.Context, bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

func linkApp(t *testing.T, links *fakeLinks) *fiber.App {
	t.Helper()
	pid := bson.NewObjectID()
	tasks := linkTasks{}
	projects := fakeProjects{projects: []*projectmodel.Project{{ID: pid, Key: "A", Name: "Alpha"}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{}, tasks, zap.NewNop())
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	New(g, tasks, projects, in, nil, zap.NewNop(), WithLinkQueries(links)).RegisterRoutes(app)
	return app
}

func get(t *testing.T, app *fiber.App, target string) (code int, body string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", target, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

// /all?link=<key> lists the shared tasks, done ones dimmed, with a chip that
// names the link and clears the filter. The link title is agent-written.
func TestLinkPage_ListsSharedTasksWithClearChip(t *testing.T) {
	key := taskmodel.LinkKey("obsidian://open?vault=v&file=meetings%2Fstandup")
	hostile := `<img src=x onerror=alert(1)>`
	link := taskmodel.Link{Title: hostile, URL: "obsidian://open?vault=v&file=meetings%2Fstandup", Key: key}
	pid := bson.NewObjectID()
	links := &fakeLinks{key: key, tasks: []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-2", Title: "open one", Status: "todo", Links: []taskmodel.Link{link}},
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Title: "finished one", Status: "done", Links: []taskmodel.Link{link}},
	}}
	code, out := get(t, linkApp(t, links), "/all?link="+url.QueryEscape(key))

	require.Equal(t, 200, code, out)
	assert.Equal(t, []string{key}, links.asked)
	assert.Contains(t, out, "A-2")
	assert.Contains(t, out, "A-1")
	assert.Contains(t, out, "t-row-done", "the finished task is listed, dimmed")
	assert.Contains(t, out, "2 tasks", "group header counts all, not open")
	assert.Contains(t, out, `href="/all"`, "the chip clears the filter")
	assert.Contains(t, out, "link: &lt;img src=x onerror=alert(1)&gt;</a>")
	assert.Contains(t, out, "t-trunc t-chip-x", "CSS clips the label and draws the ×")
	assert.NotContains(t, out, "<img src=x")
}

func TestLinkPage_RejectsBadAndLongKeys(t *testing.T) {
	links := &fakeLinks{}
	app := linkApp(t, links)
	for name, raw := range map[string]string{
		"scheme": "javascript:alert(1)",
		"long":   "https://example.com/" + strings.Repeat("a", 2100),
	} {
		code, out := get(t, app, "/all?link="+url.QueryEscape(raw))
		assert.Equal(t, 422, code, name)
		assert.Contains(t, out, "link", name)
	}
	assert.Empty(t, links.asked, "an invalid key never reaches the lookup")
}

// Other views ignore ?link=, and /all without it is the usual list.
func TestLinkPage_OnlyOnAll(t *testing.T) {
	links := &fakeLinks{}
	app := linkApp(t, links)
	code, _ := get(t, app, "/next?link=https%3A%2F%2Fexample.com")
	assert.Equal(t, 200, code)
	assert.Empty(t, links.asked)
}
