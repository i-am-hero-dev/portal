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

	viewhandler "iamhero.dev/internal/project/handlers/view"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type fakeStuck struct {
	got  int
	err  error
	made bool
}

func (f *fakeStuck) SetStuckAfter(_ context.Context, _ string, m int) error {
	f.got, f.made = m, true
	return f.err
}

func watchdogApp(t *testing.T, p *model.Project, s *fakeStuck) *fiber.App {
	t.Helper()
	svc := &mockProjectService{getByIDFn: func(context.Context, string) (*model.Project, error) { return p, nil }}
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(tenantMiddleware("test-tenant"))
	viewhandler.New(svc, zap.NewNop()).WithStuckSetter(s).RegisterRoutes(app)
	return app
}

func postMinutes(t *testing.T, app *fiber.App, id, minutes string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/projects/"+id+"/settings/watchdog", strings.NewReader(url.Values{"minutes": {minutes}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

func TestWatchdogPage_ShowsStoredLimitAndHelp(t *testing.T) {
	p := sampleProject()
	p.Settings.StuckAfterMinutes = 40
	app := watchdogApp(t, p, &fakeStuck{})
	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/settings/watchdog")
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(b), `value="40"`)
	assert.Contains(t, string(b), "help-watchdog")
}

func TestWatchdogSave_StoresAndAnswersWithTheForm(t *testing.T) {
	p, s := sampleProject(), &fakeStuck{}
	html := postMinutes(t, watchdogApp(t, p, s), p.ID.Hex(), " 25 ")
	assert.Equal(t, 25, s.got)
	assert.Contains(t, html, "Saved")
	postMinutes(t, watchdogApp(t, p, s), p.ID.Hex(), "")
	assert.Equal(t, 0, s.got, "empty means the default")
}

func TestWatchdogSave_BadValuesShowAnError(t *testing.T) {
	p := sampleProject()
	s := &fakeStuck{}
	html := postMinutes(t, watchdogApp(t, p, s), p.ID.Hex(), "soon")
	assert.Contains(t, html, "whole number")
	assert.False(t, s.made)

	s = &fakeStuck{err: errx.Validation("Enter a number of minutes from 5 to 240")}
	html = postMinutes(t, watchdogApp(t, p, s), p.ID.Hex(), "3")
	assert.Contains(t, html, "from 5 to 240")
	assert.Contains(t, html, `value="3"`, "what was typed stays")
}
