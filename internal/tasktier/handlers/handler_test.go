package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/handlers"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// fakeSets answers with a fixed Active and keeps what was saved.
type fakeSets struct {
	active tasktier.Active
	saved  string
}

func (f *fakeSets) Active(context.Context, bson.ObjectID) (tasktier.Active, error) {
	return f.active, nil
}
func (f *fakeSets) UserSet(context.Context) (tasktier.Set, error) { return tasktier.Builtin(), nil }
func (f *fakeSets) SaveUser(_ context.Context, text string) ([]tasktier.Issue, error) {
	_, issues := tasktier.ParseYAML([]byte(text))
	if len(issues) == 0 {
		f.saved = text
	}
	return issues, nil
}
func (f *fakeSets) ResetUser(context.Context) error { return nil }
func (f *fakeSets) SaveProject(ctx context.Context, _ bson.ObjectID, text string) ([]tasktier.Issue, error) {
	return f.SaveUser(ctx, text)
}
func (f *fakeSets) CopyUserToProject(context.Context, bson.ObjectID) error { return nil }
func (f *fakeSets) ClearProject(context.Context, bson.ObjectID) error      { return nil }
func (f *fakeSets) SetGates(_ context.Context, _ bson.ObjectID, on bool) error {
	f.active.Gates = on
	return nil
}

type fakeProjects struct{ p *projectmodel.Project }

func (f fakeProjects) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != f.p.ID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return f.p, nil
}

func newApp(t *testing.T, sets *fakeSets) (app *fiber.App, pid string) {
	t.Helper()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero"}
	app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.New(sets, fakeProjects{p}, zap.NewNop()).RegisterRoutes(app)
	return app, p.ID.Hex()
}

func do(t *testing.T, app *fiber.App, method, path string, form url.Values) (status int, body string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test body
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

// S3: an invalid file is reported with its line, and the page says which
// source is in force.
func TestBlock_ShowsInvalidFileWithLineAndWhatIsInForce(t *testing.T) {
	sets := &fakeSets{active: tasktier.Active{
		Source: tasktier.SourceRepo, Repo: "acme/app", SHA: "0123456789abcdef", Stale: true, Version: "abc123def456",
		Set:    tasktier.Set{{Name: "only", Describe: "d", Automerge: true}},
		Issues: []tasktier.Issue{{Line: 3, Key: "name", Message: "duplicate tier name \"a\""}},
	}}
	app, pid := newApp(t, sets)
	code, body := do(t, app, http.MethodGet, "/projects/"+pid+"/tiers/block", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "line 3: name: duplicate tier name")
	assert.Contains(t, body, "STALE")
	assert.Contains(t, body, "repo acme/app@0123456")
	assert.Contains(t, body, `href="https://github.com/acme/app/blob/0123456789abcdef/.iamhero/tier.yaml"`)
	assert.Contains(t, body, "abc123def456")
	assert.Contains(t, body, `data-dialog-open="help-tiers"`)
	assert.Contains(t, body, `id="help-tiers"`)
	assert.Contains(t, body, "tier gates")
	assert.Contains(t, body, "OFF", "gates are off by default")
	assert.Contains(t, body, `hx-post="/projects/`+pid+`/tiers/gates/on"`)
	assert.Equal(t, 1, strings.Count(body, `id="task-tiers"`), "one wrapper, so a swap never leaves a second note")
}

// The switch answers with the whole block in its new state, and turning it
// back off restores the first one.
func TestBlock_GatesSwitch(t *testing.T) {
	sets := &fakeSets{active: tasktier.Active{Source: tasktier.SourceUser, Set: tasktier.Builtin()}}
	app, pid := newApp(t, sets)
	code, body := do(t, app, http.MethodPost, "/projects/"+pid+"/tiers/gates/on", nil)
	assert.Equal(t, 200, code)
	assert.True(t, sets.active.Gates)
	assert.Contains(t, body, "agent PRs are held unless their tier allows auto-merge")
	assert.Contains(t, body, `hx-post="/projects/`+pid+`/tiers/gates/off"`)
	assert.Equal(t, 1, strings.Count(body, `class="t-note `))

	code, body = do(t, app, http.MethodPost, "/projects/"+pid+"/tiers/gates/off", nil)
	assert.Equal(t, 200, code)
	assert.False(t, sets.active.Gates)
	assert.Contains(t, body, "tiers are only shown; no tier holds a PR or a close")

	code, _ = do(t, app, http.MethodPost, "/projects/"+bson.NewObjectID().Hex()+"/tiers/gates/on", nil)
	assert.Equal(t, 404, code)
	assert.False(t, sets.active.Gates)
}

func TestBlock_Unavailable(t *testing.T) {
	sets := &fakeSets{active: tasktier.Active{Source: tasktier.SourceUnavailable, Repo: "acme/app", Issues: []tasktier.Issue{{Line: 2, Message: "bad"}}}}
	app, pid := newApp(t, sets)
	_, body := do(t, app, http.MethodGet, "/projects/"+pid+"/tiers/block", nil)
	assert.Contains(t, body, "UNAVAILABLE")
	assert.Contains(t, body, "No tier set is in force")
}

// Text from a repo file is untrusted: it must come out escaped, and a repo or
// sha that is not a plain name must not become a link.
func TestBlock_EscapesRepoFileText(t *testing.T) {
	sets := &fakeSets{active: tasktier.Active{
		Source: tasktier.SourceRepo, Repo: `x"><script>alert(1)</script>/y`, SHA: "0123456",
		Set:     tasktier.Set{{Name: "<img src=x onerror=alert(1)>", Describe: "[x](javascript:alert(1)) <script>alert(1)</script>", Paths: []string{"<b>"}}},
		Problem: "<img src=x onerror=alert(1)>",
		Issues:  []tasktier.Issue{{Message: "<script>alert(1)</script>"}},
	}}
	app, pid := newApp(t, sets)
	_, body := do(t, app, http.MethodGet, "/projects/"+pid+"/tiers/block", nil)
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "github.com/x")
}

func TestBlock_UnknownProjectIs404(t *testing.T) {
	app, _ := newApp(t, &fakeSets{})
	code, _ := do(t, app, http.MethodGet, "/projects/"+bson.NewObjectID().Hex()+"/tiers/block", nil)
	assert.Equal(t, 404, code)
	code, _ = do(t, app, http.MethodGet, "/projects/not-an-id/tiers/block", nil)
	assert.Equal(t, 404, code)
}

func TestUserEditor_SaveShowsIssuesAndKeepsTypedText(t *testing.T) {
	sets := &fakeSets{}
	app, _ := newApp(t, sets)
	code, body := do(t, app, http.MethodGet, "/settings/tiers", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, `name: &#34;contract&#34;`, "the stored set is shown as yaml")

	bad := "tiers:\n  - name: a\n  - name: a\n"
	_, body = do(t, app, http.MethodPost, "/settings/tiers", url.Values{"text": {bad}})
	assert.Contains(t, body, "line 3: name: duplicate tier name")
	assert.Contains(t, body, "- name: a", "what was typed stays in the box")
	assert.Empty(t, sets.saved)

	_, body = do(t, app, http.MethodPost, "/settings/tiers", url.Values{"text": {"tiers:\n  - name: ok\n"}})
	assert.Contains(t, body, "Saved.")
	assert.NotEmpty(t, sets.saved)
}

func TestProjectEditor_PageAndActions(t *testing.T) {
	sets := &fakeSets{active: tasktier.Active{Source: tasktier.SourceUser, Levels: []tasktier.Level{{Source: tasktier.SourceProject, Present: true}}}}
	app, pid := newApp(t, sets)
	code, body := do(t, app, http.MethodGet, "/projects/"+pid+"/tiers", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "Copy my set here")
	assert.Contains(t, body, "Remove project set")

	req := httptest.NewRequest(http.MethodPost, "/projects/"+pid+"/tiers/copy", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test body
	assert.Equal(t, "/projects/"+pid+"/tiers", resp.Header.Get("HX-Redirect"))
}
