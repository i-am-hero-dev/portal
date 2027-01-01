package handlers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runsecret/handlers"
	"iamhero.dev/internal/runsecret/service"
	"iamhero.dev/internal/runsecret/testutil"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const value = "sk_test_PLAINTEXT_VALUE"

func newApp(t *testing.T) (*fiber.App, *testutil.Store) {
	t.Helper()
	a, _, _ := testutil.NewRunner("mac<b>studio")
	st := testutil.NewStore()
	svc := service.New(st, testutil.Runners{List: []*runnermodel.Runner{a}}, testutil.Projects{}, testutil.Tasks{}, zap.NewNop())
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	g := app.Group("", func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "owner"))
		return c.Next()
	})
	handlers.New(svc).RegisterRoutes(g)
	return app, st
}

func post(t *testing.T, app *fiber.App, path string, form url.Values) (status int, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return send(t, app, req)
}

func send(t *testing.T, app *fiber.App, req *http.Request) (status int, body string) {
	t.Helper()
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw)
}

func base() string { return "/projects/" + testutil.Project.ID.Hex() + "/settings/secrets" }

func TestPage_EmptyIsOneLineAndOffUntilTheFirstKey(t *testing.T) {
	app, _ := newApp(t)
	status, body := send(t, app, httptest.NewRequest(http.MethodGet, base(), nil))
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, "no run secrets")
	require.Contains(t, body, "a runner paired later needs it entered again")
	require.Contains(t, body, "agent: true", "the agent gets only secrets marked agent: true (HERO-289)")
}

func TestSet_ThenPageShowsNamesAndStatesNeverTheValue(t *testing.T) {
	app, st := newApp(t)
	status, body := post(t, app, base(), url.Values{"name": {"STRIPE_TEST_KEY"}, "value": {value}})
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "STRIPE_TEST_KEY")
	require.Contains(t, body, "sealed for 1 runner")
	require.NotContains(t, body, value)
	require.Len(t, st.Docs, 1)

	status, body = send(t, app, httptest.NewRequest(http.MethodGet, base(), nil))
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, "STRIPE_TEST_KEY")
	require.Contains(t, body, "set")
	require.NotContains(t, body, value)
	require.NotContains(t, body, "<b>studio", "a runner name is escaped")
	require.Contains(t, body, "mac&lt;b&gt;studio")
}

func TestSet_RejectsBadNameWith422AndKeepsTheValueOutOfTheReply(t *testing.T) {
	app, st := newApp(t)
	for _, name := range []string{"stripe", "1KEY", "KEY NAME", "PATH", "", strings.Repeat("A", 65)} {
		status, body := post(t, app, base(), url.Values{"name": {name}, "value": {value}})
		require.Equal(t, http.StatusUnprocessableEntity, status, name)
		require.NotContains(t, body, value)
	}
	status, body := post(t, app, base(), url.Values{"name": {"KEY"}, "value": {""}})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.Contains(t, body, "empty")
	require.Empty(t, st.Docs)
}

func TestClear_RemovesAndUnknownIs404(t *testing.T) {
	app, st := newApp(t)
	_, _ = post(t, app, base(), url.Values{"name": {"KEY"}, "value": {value}})
	status, body := post(t, app, base()+"/KEY/clear", nil)
	require.Equal(t, http.StatusOK, status, body)
	require.Empty(t, st.Docs)
	status, _ = post(t, app, base()+"/KEY/clear", nil)
	require.Equal(t, http.StatusNotFound, status)
	status, _ = post(t, app, base()+"/lower/clear", nil)
	require.Equal(t, http.StatusUnprocessableEntity, status)
}

func TestSet_PartialSealWarnsInAmberAndNeverEchoesTheValue(t *testing.T) {
	a, _, _ := testutil.NewRunner("a")
	old := &runnermodel.Runner{Name: "old-mac"}
	st := testutil.NewStore()
	svc := service.New(st, testutil.Runners{List: []*runnermodel.Runner{a, old}}, testutil.Projects{}, testutil.Tasks{}, zap.NewNop())
	app := fiber.New()
	g := app.Group("", func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "owner"))
		return c.Next()
	})
	handlers.New(svc).RegisterRoutes(g)
	status, body := post(t, app, base(), url.Values{"name": {"KEY"}, "value": {value}})
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, `role="alert"`)
	require.Contains(t, body, "Not sealed for old-mac")
	require.NotContains(t, body, value)
}

func TestSet_MultiLineValueIs422(t *testing.T) {
	app, st := newApp(t)
	status, body := post(t, app, base(), url.Values{"name": {"KEY"}, "value": {"line1\nline2"}})
	require.Equal(t, http.StatusUnprocessableEntity, status)
	require.Contains(t, body, "single line")
	require.Empty(t, st.Docs)
}

func TestSet_UnknownProjectIs404(t *testing.T) {
	app, _ := newApp(t)
	status, _ := post(t, app, "/projects/000000000000000000000000/settings/secrets", url.Values{"name": {"KEY"}, "value": {value}})
	require.Equal(t, http.StatusNotFound, status)
}
