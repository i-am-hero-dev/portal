package vault_test

import (
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/internal/vault/mocks"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// openApp serves /vault/open to a person of tenant tA.
func openApp(s *vault.Service, tasks vault.TaskFinder) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "tA"))
		return c.Next()
	})
	vault.NewOpenHandler(s, tasks).RegisterRoutes(app)
	return app
}

func linkedTask() *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", TenantID: "tA", Links: []taskmodel.Link{{URL: "vault:notes/brief.md"}}}
}

func TestOpen_RedirectsOnlyForTheTasksOwnLinks(t *testing.T) {
	s, st := newService(t)
	st.EXPECT().ByName(in("tA"), "notes").Return(onlineVault("tA", "notes"), nil).Once()
	task := linkedTask()
	tasks := mocks.NewTaskFinder(t)
	tasks.EXPECT().GetByID(mock.Anything, task.ID.Hex()).Return(task, nil).Twice()
	app := openApp(s, tasks)
	get := func(ref string) (int, string, string) {
		resp, err := app.Test(httptest.NewRequest("GET", "/vault/open?task="+task.ID.Hex()+"&ref="+url.QueryEscape(ref), nil), dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, resp.Header.Get("Location"), string(body)
	}
	code, loc, _ := get("vault:notes/brief.md")
	assert.Equal(t, 302, code)
	assert.True(t, strings.HasPrefix(loc, "https://files.notes.test/f/"), loc)

	code, loc, body := get("vault:notes/other-secret.md")
	assert.Equal(t, 404, code, "a path not linked on the task is never signed")
	assert.Empty(t, loc)
	assert.Contains(t, body, "not on the task")
	assert.Contains(t, body, `href="/tasks/`+task.ID.Hex()+`"`, "a page with a way back, not bare text")
	assert.Contains(t, body, `href="/profile#vaults"`)
}

// A cross-site page (<img src=/vault/open?…>) must not mint a link.
func TestOpen_RefusesCrossSiteRequests(t *testing.T) {
	assert.True(t, vault.FromOwnSite(""))
	assert.True(t, vault.FromOwnSite("same-origin"))
	assert.True(t, vault.FromOwnSite("none"))
	assert.False(t, vault.FromOwnSite("cross-site"))
	assert.False(t, vault.FromOwnSite("same-site"))

	// Mocks without expectations: a refused request reads no task and no vault.
	s, _ := newService(t)
	task := linkedTask()
	app := openApp(s, mocks.NewTaskFinder(t))
	req := httptest.NewRequest("GET", "/vault/open?task="+task.ID.Hex()+"&ref="+url.QueryEscape("vault:notes/brief.md"), nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Empty(t, resp.Header.Get("Location"))
	assert.NotEqual(t, 302, resp.StatusCode)
}
