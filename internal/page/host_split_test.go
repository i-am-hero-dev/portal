package page

import (
	"context"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
)

const testPublicOrigin = "https://iamhero.link"

// twoKinds serves both kinds from the one source, like the real service.
type twoKinds struct{ pages []*Page }

func (f twoKinds) BySlug(_ context.Context, slug string) (*Page, error) {
	for _, p := range f.pages {
		if p.Slug == slug {
			return p, nil
		}
	}
	return nil, ErrNotFound
}

func (f twoKinds) Bytes(context.Context, *Page) ([]byte, error) { return []byte(payloadHTML), nil }

const (
	taskSlug   = "TaskPageSlug0000000000"
	publicSlug = "PublicPageSlug00000000"
)

// splitApp mounts the two hosts the way hub_pages.go does when a public site of
// its own is configured, in front of a hub that would set a cookie.
func splitApp(t *testing.T) *fiber.App {
	t.Helper()
	app := fiber.New()
	src := twoKinds{pages: []*Page{
		{ID: bson.NewObjectID(), Slug: taskSlug, Kind: KindQuestions, Title: "t", SHA256: "a"},
		{ID: bson.NewObjectID(), Slug: publicSlug, Kind: KindPublic, Title: "p", SHA256: "b"},
	}}
	Mount(app, HostConfig{Host: "iamhero.link", PagesOrigin: testPublicOrigin, HubOrigin: testHubOrigin, OnlyKind: KindPublic}, src, zap.NewNop())
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin, OnlyKind: KindQuestions, PublicRedirectTo: testPublicOrigin}, src, zap.NewNop())
	app.Use(func(c fiber.Ctx) error {
		c.Cookie(&fiber.Cookie{Name: "session", Value: "secret"})
		return c.SendStatus(hubMarker)
	})
	return app
}

func TestSplit_PublicSiteServesOnlyPublicPages(t *testing.T) {
	app := splitApp(t)
	resp, body := get(t, app, "iamhero.link", "/p/"+publicSlug, map[string]string{"Sec-Fetch-Dest": "iframe"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, payloadHTML, body, "the stored bytes, untouched")
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "sandbox allow-scripts")
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "frame-ancestors "+testHubOrigin+" "+testPublicOrigin, "framed by itself (the strip), never by the task pages site")
	assert.Empty(t, resp.Header.Values("Set-Cookie"), "the hub's cookie machinery never runs here")

	resp, _ = get(t, app, "iamhero.link", "/q/"+taskSlug, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a task page is not served on the public site")
	resp, _ = get(t, app, "iamhero.link", "/p/"+taskSlug, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "and not under the other prefix either")
	resp, _ = get(t, app, "iamhero.link", "/tasks", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "no hub route answers on the public site")
	assert.Empty(t, resp.Header.Values("Set-Cookie"))
}

func TestSplit_TaskSiteRedirectsOldPublicLinks(t *testing.T) {
	app := splitApp(t)
	resp, _ := get(t, app, "iamhero.page", "/q/"+taskSlug, map[string]string{"Sec-Fetch-Dest": "iframe"})
	assert.Equal(t, http.StatusOK, resp.StatusCode, "task pages stay where they are")

	resp, _ = get(t, app, "iamhero.page", "/p/"+publicSlug, nil)
	require.Equal(t, http.StatusPermanentRedirect, resp.StatusCode)
	assert.Equal(t, testPublicOrigin+"/p/"+publicSlug, resp.Header.Get("Location"))
	assert.Empty(t, resp.Header.Values("Set-Cookie"))

	resp, _ = get(t, app, "iamhero.page", "/p/not-a-slug!", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "only a well-formed slug is redirected")
}

func TestSplit_WithoutPublicSiteBothKindsStayTogether(t *testing.T) {
	app := fiber.New()
	src := twoKinds{pages: []*Page{{ID: bson.NewObjectID(), Slug: publicSlug, Kind: KindPublic, Title: "p", SHA256: "b"}}}
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin}, src, zap.NewNop())
	resp, _ := get(t, app, "iamhero.page", "/p/"+publicSlug, map[string]string{"Sec-Fetch-Dest": "iframe"})
	assert.Equal(t, http.StatusOK, resp.StatusCode, "no OnlyKind: as before")
}
