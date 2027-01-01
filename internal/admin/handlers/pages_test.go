package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/admin/handlers"
	"iamhero.dev/internal/admin/model"
	adminservice "iamhero.dev/internal/admin/service"
	authmw "iamhero.dev/internal/auth/middleware"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// fakeModerator records what the owner switched off.
type fakeModerator struct {
	pages    map[string]string // slug -> title
	accounts map[string]bool
	reasons  []string
}

func (f *fakeModerator) DisablePage(_ context.Context, slug, reason string) (string, error) {
	title, ok := map[string]string{"AAAAAAAAAAAAAAAAAAAAAA": "Pick a frame"}[slug]
	if !ok {
		return "", errx.NotFound("page not found")
	}
	f.pages[slug] = title
	f.reasons = append(f.reasons, reason)
	return title, nil
}

func (f *fakeModerator) EnablePage(_ context.Context, slug string) error {
	delete(f.pages, slug)
	return nil
}

func (f *fakeModerator) DisableAccount(_ context.Context, id, reason string) (int64, error) {
	f.accounts[id] = true
	f.reasons = append(f.reasons, reason)
	return 3, nil
}

func (f *fakeModerator) EnableAccount(_ context.Context, id string) (int64, error) {
	delete(f.accounts, id)
	return 3, nil
}

func (f *fakeModerator) Takedowns(context.Context) ([]model.Takedown, error) {
	out := make([]model.Takedown, 0, len(f.pages)+len(f.accounts))
	for slug, title := range f.pages {
		out = append(out, model.Takedown{Scope: model.TakedownPage, Value: slug, Label: title, At: time.Now()})
	}
	for id := range f.accounts {
		out = append(out, model.Takedown{Scope: model.TakedownAccount, Value: id, At: time.Now()})
	}
	return out, nil
}

func pagesApp(t *testing.T) (*fiber.App, *fakeModerator) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sessionHandler, _ := session.NewWithStore()
	app.Use(sessionHandler)
	app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			c.SetContext(tenant.Set(c.Context(), u))
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
		}
		return c.Next()
	})
	email := func(_ context.Context, id string) (string, error) {
		return map[string]string{"owner": "owner@example.com", "other": "bob@example.org"}[id], nil
	}
	st := &fakeStore{sum: &model.Summary{}, users: map[string]*model.User{
		"u1": {ID: "u1", Email: "alice@example.org", RateTier: bmodel.RateSimple},
	}}
	svc, err := adminservice.New(st)
	require.NoError(t, err)
	mod := &fakeModerator{pages: map[string]string{}, accounts: map[string]bool{}}
	handlers.New(svc, handlers.Gate([]string{"owner@example.com"}, email), zap.NewNop()).WithPages(mod).RegisterRoutes(app)
	return app, mod
}

func postForm(t *testing.T, app *fiber.App, path string, form url.Values, user string) (status int, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func TestAdminPages_OnlyTheOwnerSwitchesPagesOff(t *testing.T) {
	app, mod := pagesApp(t)
	form := url.Values{"target": {"AAAAAAAAAAAAAAAAAAAAAA"}}
	code, _ := postForm(t, app, "/admin/pages/disable", form, "other")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = postForm(t, app, "/admin/pages/disable", form, "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Empty(t, mod.pages)
}

func TestAdminPages_DisablePageByAddressThenEnable(t *testing.T) {
	app, mod := pagesApp(t)
	code, body := postForm(t, app, "/admin/pages/disable", url.Values{"target": {"https://iamhero.page/p/AAAAAAAAAAAAAAAAAAAAAA"}, "reason": {"phishing"}}, "owner")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, "Switched off the page")
	assert.Contains(t, body, "Pick a frame")
	assert.Equal(t, []string{"phishing"}, mod.reasons)
	require.Contains(t, mod.pages, "AAAAAAAAAAAAAAAAAAAAAA")

	code, body = postForm(t, app, "/admin/pages/enable", url.Values{"scope": {"page"}, "value": {"AAAAAAAAAAAAAAAAAAAAAA"}}, "owner")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, mod.pages)
	assert.Contains(t, body, "nothing is switched off")
}

func TestAdminPages_DisableAccountByEmail(t *testing.T) {
	app, mod := pagesApp(t)
	code, body := postForm(t, app, "/admin/pages/disable", url.Values{"target": {"Alice@Example.org"}}, "owner")
	require.Equal(t, http.StatusOK, code)
	assert.True(t, mod.accounts["u1"])
	assert.Contains(t, body, "Switched off 3 pages of alice@example.org")

	code, _ = postForm(t, app, "/admin/pages/disable", url.Values{"target": {"nobody@example.org"}}, "owner")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = postForm(t, app, "/admin/pages/disable", url.Values{"target": {"  "}}, "owner")
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	code, _ = postForm(t, app, "/admin/pages/enable", url.Values{"scope": {"bogus"}, "value": {"x"}}, "owner")
	assert.Equal(t, http.StatusUnprocessableEntity, code)
}

// What the panel shows back (the owner's reason, a page title) is text, never markup.
func TestAdminPages_PanelEscapesText(t *testing.T) {
	app, mod := pagesApp(t)
	mod.pages["BBBBBBBBBBBBBBBBBBBBBB"] = `<img src=x onerror=alert(1)>`
	code, body := postForm(t, app, "/admin/pages/enable", url.Values{"scope": {"page"}, "value": {"zzz"}}, "owner")
	require.Equal(t, http.StatusOK, code)
	assert.NotContains(t, body, "<img src=x")
}
