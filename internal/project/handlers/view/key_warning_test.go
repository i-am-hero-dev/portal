package view_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/project"
	viewhandler "iamhero.dev/internal/project/handlers/view"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/dockertool"
)

type fakeWatcher struct {
	elsewhere bool
	err       error
	asked     string
}

func (f *fakeWatcher) ProjectKeyElsewhere(_ context.Context, _, key string) (bool, error) {
	f.asked = key
	return f.elsewhere, f.err
}

func createApp(w *fakeWatcher, signedIn bool) *fiber.App {
	p := sampleProject()
	p.Key = "HERO"
	svc := &mockProjectService{
		createFn:  func(context.Context, *project.CreateInput) (*model.Project, error) { return p, nil },
		getByIDFn: func(context.Context, string) (*model.Project, error) { return p, nil },
	}
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	sh, _ := session.NewWithStore()
	app.Use(sh)
	app.Use(func(c fiber.Ctx) error {
		if signedIn {
			session.FromContext(c).Set(authmw.SessionKeyUserID, "alice")
		}
		return c.Next()
	})
	app.Use(tenantMiddleware("tenant-x"))
	viewhandler.New(svc, zap.NewNop()).WithKeyWatcher(w).RegisterRoutes(app)
	return app
}

// postCreate posts the create form and returns the status and HX-Redirect.
func postCreate(t *testing.T, app *fiber.App) (status int, redirect string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/projects", strings.NewReader(url.Values{"name": {"Hero"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, resp.Header.Get("HX-Redirect")
}

// S4: the project is created either way; when another of my tenants has the
// same key the page it lands on says so.
func TestCreate_WarnsWhenTheKeyIsInAnotherTenant(t *testing.T) {
	w := &fakeWatcher{elsewhere: true}
	app := createApp(w, true)
	status, to := postCreate(t, app)
	assert.Equal(t, http.StatusCreated, status, "created, not blocked")
	assert.Equal(t, "HERO", w.asked)
	assert.True(t, strings.HasSuffix(to, "?dupkey=1"), to)

	req := httptest.NewRequest(http.MethodGet, to, nil)
	page, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = page.Body.Close() }()
	b, _ := io.ReadAll(page.Body)
	assert.Contains(t, string(b), "Another of your tenants already has a project with the key HERO")
}

func TestCreate_NoWarningWhenKeyIsFreeOrCheckFails(t *testing.T) {
	for name, w := range map[string]*fakeWatcher{
		"free":         {},
		"check failed": {elsewhere: true, err: errors.New("mongo down")},
	} {
		status, to := postCreate(t, createApp(w, true))
		assert.Equal(t, http.StatusCreated, status, name)
		assert.NotContains(t, to, "dupkey", name)
	}
	// Signed out (a token): no person, no check.
	w := &fakeWatcher{elsewhere: true}
	status, _ := postCreate(t, createApp(w, false))
	assert.Equal(t, http.StatusCreated, status)
	assert.Empty(t, w.asked)
}
