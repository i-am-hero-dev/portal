package vault

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type oneTask struct{ t *taskmodel.Task }

func (o oneTask) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if id != o.t.ID.Hex() {
		return nil, errx.NotFound("task not found")
	}
	return o.t, nil
}

func TestOpen_RedirectsOnlyForTheTasksOwnLinks(t *testing.T) {
	s := newService(t)
	online(t, s, "tA", "notes")
	task := &taskmodel.Task{Key: "HERO-1", Links: []taskmodel.Link{{URL: "vault:notes/brief.md"}}}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "tA"))
		return c.Next()
	})
	NewOpenHandler(s, oneTask{task}).RegisterRoutes(app)
	get := func(ref string) (int, string, string) {
		resp, err := app.Test(httptest.NewRequest("GET", "/vault/open?task="+task.ID.Hex()+"&ref="+url.QueryEscape(ref), nil))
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

func TestHasLink_IncludesTheSource(t *testing.T) {
	task := &taskmodel.Task{Source: &taskmodel.Source{URL: "vault:notes/m.md"}}
	assert.True(t, HasLink(task, "vault:notes/m.md"))
	assert.False(t, HasLink(task, "vault:notes/other.md"))
}

// A cross-site page (<img src=/vault/open?…>) must not mint a link.
func TestOpen_RefusesCrossSiteRequests(t *testing.T) {
	assert.True(t, fromOwnSite(""))
	assert.True(t, fromOwnSite("same-origin"))
	assert.True(t, fromOwnSite("none"))
	assert.False(t, fromOwnSite("cross-site"))
	assert.False(t, fromOwnSite("same-site"))

	s := newService(t)
	online(t, s, "tA", "notes")
	task := &taskmodel.Task{Key: "HERO-1", Links: []taskmodel.Link{{URL: "vault:notes/brief.md"}}}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "tA"))
		return c.Next()
	})
	NewOpenHandler(s, oneTask{task}).RegisterRoutes(app)
	req := httptest.NewRequest("GET", "/vault/open?task="+task.ID.Hex()+"&ref="+url.QueryEscape("vault:notes/brief.md"), nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Empty(t, resp.Header.Get("Location"))
	assert.NotEqual(t, 302, resp.StatusCode)
}

// vault_link (MCP) opens only links a person added; the source has no author
// and never counts (HERO-264).
func TestHasHumanLink(t *testing.T) {
	task := &taskmodel.Task{
		Source: &taskmodel.Source{URL: "vault:notes/m.md"},
		Links:  []taskmodel.Link{{URL: "vault:notes/mine.md"}, {URL: "vault:notes/bot.md", ByAgent: true}},
	}
	assert.True(t, HasHumanLink(task, "vault:notes/mine.md"))
	assert.False(t, HasHumanLink(task, "vault:notes/bot.md"))
	assert.False(t, HasHumanLink(task, "vault:notes/m.md"))
	assert.False(t, HasHumanLink(task, "vault:notes/none.md"))
}
