package view_test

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
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	viewhandler "iamhero.dev/internal/project/handlers/view"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/dockertool"
)

// fakeGoalsPRD records what the Goals handlers pass to the PRD service.
type fakeGoalsPRD struct {
	project.PRDService
	owner              bool
	text, reason, base string
	token              string
	accepted, rejected bool
	err                error
	p                  *model.Project
}

func (f *fakeGoalsPRD) PRDVersions(context.Context, string) ([]*model.PRDVersion, error) {
	return nil, nil
}

func (f *fakeGoalsPRD) SavePRD(ctx context.Context, _, text, reason, base string) (*model.Project, error) {
	f.owner, f.text, f.reason, f.base = project.IsOwnerSession(ctx), text, reason, base
	return f.p, f.err
}

func (f *fakeGoalsPRD) AcceptPRDDraft(ctx context.Context, _, token string) (*model.Project, error) {
	f.owner, f.token, f.accepted = project.IsOwnerSession(ctx), token, true
	return f.p, f.err
}

func (f *fakeGoalsPRD) RejectPRDDraft(ctx context.Context, _, token string) (*model.Project, error) {
	f.owner, f.token, f.rejected = project.IsOwnerSession(ctx), token, true
	return f.p, f.err
}

func newGoalsApp(p *model.Project, prd *fakeGoalsPRD) *fiber.App {
	svc := &mockProjectService{getByIDFn: func(context.Context, string) (*model.Project, error) { return p, nil }}
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(tenantMiddleware("test-tenant"))
	viewhandler.New(svc, zap.NewNop()).WithPRD(prd).RegisterRoutes(app)
	return app
}

// send posts a form and returns the status and the HX-Redirect header.
func send(t *testing.T, app *fiber.App, method, path string, form url.Values) (status int, redirect string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("HX-Redirect")
}

// The web handlers mark the owner's session and pass the token of what the
// owner saw: the editor's base, the draft's token.
func TestGoals_WritesCarryOwnerSessionAndTokens(t *testing.T) {
	p := sampleProject()
	prd := &fakeGoalsPRD{p: p}
	app := newGoalsApp(p, prd)
	base := "/projects/" + p.ID.Hex() + "/goals"

	status, redirect := send(t, app, http.MethodPut, base, url.Values{"prd": {"## Why\nx"}, "reason": {"r"}, "base": {"123"}})
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, base, redirect)
	assert.True(t, prd.owner)
	assert.Equal(t, "123", prd.base)

	prd.owner = false
	status, _ = send(t, app, http.MethodPost, base+"/draft/accept", url.Values{"token": {"456"}})
	require.Equal(t, http.StatusOK, status)
	assert.True(t, prd.owner && prd.accepted)
	assert.Equal(t, "456", prd.token)

	prd.owner = false
	status, _ = send(t, app, http.MethodPost, base+"/draft/reject", url.Values{"token": {"789"}})
	require.Equal(t, http.StatusOK, status)
	assert.True(t, prd.owner && prd.rejected)
	assert.Equal(t, "789", prd.token)
}

// A replaced draft comes back as 409, not as a silent accept.
func TestGoals_ChangedDraftIsConflict(t *testing.T) {
	p := sampleProject()
	app := newGoalsApp(p, &fakeGoalsPRD{p: p, err: project.ErrPRDDraftChanged})
	status, _ := send(t, app, http.MethodPost, "/projects/"+p.ID.Hex()+"/goals/draft/accept", url.Values{"token": {"1"}})
	assert.Equal(t, http.StatusConflict, status)
}

// The editor carries the PRD token; the draft buttons carry the draft token;
// the draft slot is served alone (no history) for the refresh after a turn.
func TestGoals_PageCarriesTokensAndDraftSlot(t *testing.T) {
	p := sampleProject()
	p.PRDDraft = &model.PRDDraft{Text: "proposed", AuthorName: "goals interview", ProposedAt: p.CreatedAt}
	app := newGoalsApp(p, &fakeGoalsPRD{p: p})
	base := "/projects/" + p.ID.Hex() + "/goals"

	body := read(t, app, base+"?edit=1")
	assert.Contains(t, body, `name="base" value="0"`)

	body = read(t, app, base)
	assert.Contains(t, body, `hx-vals="{&#34;token&#34;:&#34;`+p.PRDDraft.Token()+`&#34;}"`)

	body = read(t, app, base+"/draft")
	assert.Contains(t, body, `id="goals-draft"`)
	assert.Contains(t, body, "proposed")
	assert.NotContains(t, body, "goals-hist-h")
}

// read GETs a page and returns its body (status 200 required).
func read(t *testing.T, app *fiber.App, path string) string {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

// A changed draft also tells the page to refresh its draft slot.
func TestGoals_ChangedDraftRefreshesSlot(t *testing.T) {
	p := sampleProject()
	app := newGoalsApp(p, &fakeGoalsPRD{p: p, err: project.ErrPRDDraftChanged})
	req := httptest.NewRequest(http.MethodPost, "/projects/"+p.ID.Hex()+"/goals/draft/reject", strings.NewReader("token=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, "task-changed", resp.Header.Get("HX-Trigger"))
}

// The editor page has a bare slot: no refresh that could drop a draft above the form.
func TestGoals_EditorSlotDoesNotRefresh(t *testing.T) {
	p := sampleProject()
	app := newGoalsApp(p, &fakeGoalsPRD{p: p})
	body := read(t, app, "/projects/"+p.ID.Hex()+"/goals?edit=1")
	assert.Contains(t, body, `<div id="goals-draft"></div>`)
	assert.NotContains(t, body, "task-changed from:body")
}
