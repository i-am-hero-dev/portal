package view_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	agentmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/wal"
	viewhandler "iamhero.dev/internal/wal/handlers/view"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

var projectID = bson.NewObjectID()

type fakeWAL struct {
	wal.Service
	entries []model.Entry
	in      []wal.ReadInput
}

func (f *fakeWAL) Read(_ context.Context, in *wal.ReadInput) ([]model.Entry, error) {
	f.in = append(f.in, *in)
	if in.Kind == "BAD" {
		return nil, errx.Validation("kind must be RESULT, DECISION, LIVE or NOTE")
	}
	return f.entries, nil
}

type fakeProjects struct{}

func (fakeProjects) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != projectID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return &projectmodel.Project{ID: projectID, Key: "DEMO", Name: "Demo"}, nil
}

type fakeRepos struct{ remotes []string }

func (f fakeRepos) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	var l agentevent.RouteList
	for _, r := range f.remotes {
		l.Routes = append(l.Routes, agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: r})
	}
	return &l, nil
}

func newApp(w *fakeWAL, repos viewhandler.Repos) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := http.StatusInternalServerError
		var de *errx.Error
		if errors.As(err, &de) {
			code = errx.HTTPStatus(err)
		}
		return c.Status(code).SendString(err.Error())
	}})
	viewhandler.New(w, fakeProjects{}, repos, zap.NewNop()).RegisterRoutes(app)
	return app
}

func get(t *testing.T, app *fiber.App, path string) (code int, body string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func entry(title, body string) model.Entry {
	return model.Entry{
		ID: bson.NewObjectID(), ProjectKey: "DEMO", Kind: model.KindResult, Title: title, Body: body,
		TaskKeys: []string{"DEMO-12"}, Commits: []string{"abcdef1234567"}, Author: "alice", CreatedAt: utc.Now(),
	}
}

func TestFeed_RendersEntryWithLinks(t *testing.T) {
	w := &fakeWAL{entries: []model.Entry{entry("DEMO-12 shipped", "- result: ok **bold**")}}
	code, body := get(t, newApp(w, fakeRepos{remotes: []string{"github.com/acme/demo"}}), "/projects/"+projectID.Hex()+"/wal/feed?kind=result&task=demo-12&q=ok")
	require.Equal(t, 200, code)
	assert.Contains(t, body, "DEMO-12 shipped")
	assert.Contains(t, body, `href="/t/DEMO-12"`)
	assert.Contains(t, body, `href="https://github.com/acme/demo/commit/abcdef1234567"`)
	assert.Contains(t, body, "<strong>bold</strong>")
	assert.Contains(t, body, "wal-entry-DEMO from:body")
	require.Len(t, w.in, 1)
	assert.Equal(t, "RESULT", w.in[0].Kind)
	assert.Equal(t, "DEMO-12", w.in[0].TaskKey)
	assert.Equal(t, "ok", w.in[0].Query)
	assert.Equal(t, 31, w.in[0].Limit, "one more than a page tells whether an older page exists")
}

func TestFeed_TwoReposOrNoneMeansNoCommitLink(t *testing.T) {
	w := &fakeWAL{entries: []model.Entry{entry("t", "")}}
	for _, repos := range []viewhandler.Repos{nil, fakeRepos{remotes: []string{"github.com/acme/a", "github.com/acme/b"}}, fakeRepos{remotes: []string{"gitlab.com/acme/a"}}} {
		_, body := get(t, newApp(w, repos), "/projects/"+projectID.Hex()+"/wal/feed")
		assert.NotContains(t, body, "/commit/")
		assert.Contains(t, body, "abcdef12", "the short code is still shown")
	}
}

func TestFeed_AgentTextIsNeverLiveMarkup(t *testing.T) {
	w := &fakeWAL{entries: []model.Entry{entry(`<img src=x onerror=alert(1)>`, "<script>alert(1)</script>\n\n[x](javascript:alert(1))")}}
	w.entries[0].Author = `<b onmouseover=alert(1)>`
	_, body := get(t, newApp(w, nil), "/projects/"+projectID.Hex()+"/wal/feed")
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript:`)
	assert.NotContains(t, body, "<b onmouseover")
}

func TestFeed_PagingAndEmptyAndErrors(t *testing.T) {
	var many []model.Entry
	for i := 0; i < 31; i++ {
		many = append(many, entry("t", ""))
	}
	w := &fakeWAL{entries: many}
	app := newApp(w, nil)
	_, body := get(t, app, "/projects/"+projectID.Hex()+"/wal/feed")
	assert.Contains(t, body, "30 shown")
	assert.Contains(t, body, "before="+many[29].ID.Hex(), "OLDER points at the last entry shown")
	_, body = get(t, app, "/projects/"+projectID.Hex()+"/wal/feed?before="+many[29].ID.Hex())
	assert.NotContains(t, body, "wal-entry-DEMO", "an older page does not move on a push")
	assert.Contains(t, body, "NEWEST")

	w.entries = nil
	_, body = get(t, app, "/projects/"+projectID.Hex()+"/wal/feed")
	assert.Contains(t, body, "no entries yet")
	_, body = get(t, app, "/projects/"+projectID.Hex()+"/wal/feed?q=zzz")
	assert.Contains(t, body, "no entry matches this filter")

	code, _ := get(t, app, "/projects/"+bson.NewObjectID().Hex()+"/wal/feed")
	assert.Equal(t, 404, code)
	_, body = get(t, app, "/projects/"+projectID.Hex()+"/wal/feed?kind=bad")
	assert.NotContains(t, body, "no entry matches", "a refused filter is not reported as an empty result")
	assert.NotContains(t, body, "no entries yet")

	code, body = get(t, app, "/projects/"+projectID.Hex()+"/wal?kind=bad")
	require.Equal(t, 200, code)
	assert.Contains(t, body, "kind must be RESULT, DECISION, LIVE or NOTE", "the full page says what is wrong with the filter")
}
