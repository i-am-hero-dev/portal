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

type fakePace struct {
	repairs, back int
	made          bool
	err           error
}

func (f *fakePace) SetPaceLimits(_ context.Context, _ string, r, b int) error {
	f.repairs, f.back, f.made = r, b, true
	return f.err
}

func paceApp(t *testing.T, p *model.Project, s *fakePace) *fiber.App {
	t.Helper()
	svc := &mockProjectService{getByIDFn: func(context.Context, string) (*model.Project, error) { return p, nil }}
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(tenantMiddleware("test-tenant"))
	viewhandler.New(svc, zap.NewNop()).WithPaceLimits(s).RegisterRoutes(app)
	return app
}

func postPace(t *testing.T, app *fiber.App, id string, form url.Values) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/projects/"+id+"/settings/pace", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

func TestPaceLimitsPage_ShowsStoredLimitsAndHelp(t *testing.T) {
	p := sampleProject()
	p.Settings.PaceRepairsPct = 30
	app := paceApp(t, p, &fakePace{})
	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/settings/pace")
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(b), `value="30"`)
	assert.Contains(t, string(b), `placeholder="default 2"`, "an unset limit shows its default")
	assert.Contains(t, string(b), "help-pace-limits")
	for _, said := range []string{
		"7 days back from the moment of the count", "tasks cancelled without being done", "deleted tasks", "a parent task that closed by itself", "parent task that opened by itself because of its subtasks is not counted",
		"each rollback counts once, in the week when it was first reported", "without an id is not counted", "no release to production on record",
		"a task counts once, in the week when it was last opened again", "commit subjects", "revert commits",
	} {
		assert.Contains(t, string(b), said, "the help names what is counted and what is not")
	}
}

func TestPaceLimits_Save(t *testing.T) {
	for name, c := range map[string]struct {
		repairs, back string
		wantR, wantB  int
		stored        bool
		err           error
		says          string
	}{
		"both":               {repairs: "40", back: "3", wantR: 40, wantB: 3, stored: true, says: "Saved · repairs 40 % · taken back 3"},
		"empty is default":   {stored: true, says: "Saved · repairs default (50 %) · taken back default (2)"},
		"zero":               {repairs: "0", says: "Repairs: enter a whole number"},
		"not a number":       {back: "two", says: "Taken back: enter a whole number"},
		"refused by service": {repairs: "101", wantR: 101, stored: true, err: errx.Validation("Repairs: enter a percent from 1 to 100"), says: "Repairs: enter a percent from 1 to 100"},
	} {
		t.Run(name, func(t *testing.T) {
			p, s := sampleProject(), &fakePace{err: c.err}
			body := postPace(t, paceApp(t, p, s), p.ID.Hex(), url.Values{"repairs": {c.repairs}, "takenBack": {c.back}})
			assert.Contains(t, body, c.says)
			assert.Equal(t, c.stored, s.made)
			if c.stored {
				assert.Equal(t, []int{c.wantR, c.wantB}, []int{s.repairs, s.back})
			}
			if c.repairs != "" {
				assert.Contains(t, body, `value="`+c.repairs+`"`, "what was typed stays")
			}
		})
	}
}
