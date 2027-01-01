package web

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/thought"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/dockertool"
)

// The fakes embed the interface and implement only what the sidebar reads;
// any other call panics, which keeps the test honest about what it covers.
type fakeTasks struct {
	task.Service
	tasks []*taskmodel.Task
}

func (f fakeTasks) WorkingSet(context.Context, time.Time) ([]*taskmodel.Task, error) {
	return f.tasks, nil
}

type fakeProjects struct {
	project.Service
	projects []*projectmodel.Project
}

func (f fakeProjects) List(context.Context) ([]*projectmodel.Project, error) { return f.projects, nil }

type fakeThoughts struct {
	thought.Service
	inbox []*thoughtmodel.Thought
}

func (f fakeThoughts) ListInbox(context.Context) ([]*thoughtmodel.Thought, error) {
	return f.inbox, nil
}

type fakePerspectives struct{ gtd.Storage }

func (fakePerspectives) List(context.Context) ([]*gtd.Perspective, error) { return nil, nil }

type fakeHolds struct{ gtd.TagHoldStorage }

func (fakeHolds) OnHold(context.Context) ([]string, error) { return nil, nil }

// sidebarApp wires the real handler to fakes: 2 inbox items and one flagged
// open task, so the badges "inbox 2" and "flagged 1" are expected.
func sidebarApp(t *testing.T) *fiber.App {
	t.Helper()
	pid := bson.NewObjectID()
	tasks := fakeTasks{tasks: []*taskmodel.Task{{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Title: "t", Status: "todo", Flagged: true}}}
	projects := fakeProjects{projects: []*projectmodel.Project{{ID: pid, Key: "A", Name: "A"}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{inbox: []*thoughtmodel.Thought{{}, {}}}, tasks, zap.NewNop())
	require.NoError(t, err)
	app := fiber.New()
	New(g, tasks, projects, in, nil, zap.NewNop()).RegisterRoutes(app)
	return app
}

func fetch(t *testing.T, app *fiber.App, path string) string {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Current-URL", "http://hub.test/inbox")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

// The phone strip is refreshed from /gtd/sidebar?variant=strip after every
// change and navigation; the refreshed fragment must carry the same badges as
// the first one (the static placeholder has none).
func TestSidebar_StripVariantCarriesCounts(t *testing.T) {
	out := fetch(t, sidebarApp(t), "/gtd/sidebar?variant=strip")
	assert.Contains(t, out, `class="t-strip"`, "the strip variant, not the sidebar")
	assert.Regexp(t, `<a href="/inbox"[^>]*>\s*inbox\s*<span[^>]*data-count-key="inbox"[^>]*>\s*2</span>\s*</a>`, out)
	assert.Regexp(t, `<a href="/flagged">\s*flagged\s*<span[^>]*data-count-key="flagged"[^>]*>\s*1</span>\s*</a>`, out)
}

func TestSidebar_NavVariantCarriesTheSameCounts(t *testing.T) {
	out := fetch(t, sidebarApp(t), "/gtd/sidebar")
	assert.NotContains(t, out, `class="t-strip"`)
	assert.Contains(t, out, "inbox")
	assert.Regexp(t, `>\s*2\s*<`, out)
}

// Both variants carry the time their numbers were taken, so the page can keep
// the newer of a fetched sidebar and a pushed counts event.
func TestSidebar_CarriesTheTimeOfItsNumbers(t *testing.T) {
	for _, path := range []string{"/gtd/sidebar", "/gtd/sidebar?variant=strip"} {
		out := fetch(t, sidebarApp(t), path)
		assert.Regexp(t, `data-counts-at="1[0-9]{12}"`, out, path)
	}
}
