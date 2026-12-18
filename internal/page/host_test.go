package page

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
)

const (
	testHubOrigin   = "https://iamhero.dev"
	testPagesOrigin = "https://iamhero.page"
	testSlug        = "AbCdEfGhIjKlMnOpQrStUv"
	// hubMarker is what the stand-in hub answers: a test that sees it knows
	// the request reached the hub's routes.
	hubMarker = http.StatusTeapot
)

// payloadHTML is hostile on purpose; the pages host must hand it over as is,
// under the sandbox policy, never interpret it.
const payloadHTML = `<html><body><img src=x onerror=alert(1)><script>document.cookie</script></body></html>`

type fakeSource struct{ page *Page }

func (f fakeSource) BySlug(_ context.Context, slug string) (*Page, error) {
	if f.page != nil && slug == f.page.Slug {
		return f.page, nil
	}
	return nil, ErrNotFound
}

func (f fakeSource) Bytes(context.Context, *Page) ([]byte, error) { return []byte(payloadHTML), nil }

// newTestApp mounts the pages host in front of a stand-in hub that would set
// a session cookie on any path, like the real hub's first-visit middleware.
func newTestApp(t *testing.T) *fiber.App {
	t.Helper()
	app := fiber.New()
	p := &Page{ID: bson.NewObjectID(), Slug: testSlug, Kind: KindQuestions, Title: `<img src=x onerror=alert(1)>`, TaskKey: "HERO-12", SHA256: "abc123"}
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin}, fakeSource{page: p}, zap.NewNop())
	app.Use(func(c fiber.Ctx) error {
		c.Cookie(&fiber.Cookie{Name: "session", Value: "secret"})
		return c.SendStatus(hubMarker)
	})
	return app
}

// reply is the part of a response the tests look at; the body is already read
// and closed.
type reply struct {
	StatusCode int
	Header     http.Header
}

func get(t *testing.T, app *fiber.App, host, path string, hdr map[string]string) (rep reply, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return reply{StatusCode: resp.StatusCode, Header: resp.Header}, string(b)
}

// assertLocked checks what must hold for every answer on the pages host.
func assertLocked(t *testing.T, resp reply) {
	t.Helper()
	assert.NotEmpty(t, resp.Header.Get("Content-Security-Policy"), "a CSP on every response")
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "default-src 'none'")
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", resp.Header.Get("Referrer-Policy"))
	assert.Empty(t, resp.Header.Values("Set-Cookie"), "no cookies on the pages host, ever")
	assert.NotEqual(t, hubMarker, resp.StatusCode, "the hub must not answer on the pages host")
}

func TestHost_ServesPageUnderSandboxPolicy(t *testing.T) {
	resp, body := get(t, newTestApp(t), "iamhero.page", "/q/"+testSlug, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assertLocked(t, resp)
	assert.Equal(t, Policy(testHubOrigin, testPagesOrigin), resp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Equal(t, `"abc123"`, resp.Header.Get("ETag"))
	assert.Equal(t, "private, no-cache", resp.Header.Get("Cache-Control"))
	assert.Equal(t, payloadHTML, body, "bytes are served as stored, never rewritten")
}

func TestHost_PolicyHasTheSandboxDirectives(t *testing.T) {
	csp := Policy(testHubOrigin, testPagesOrigin)
	for _, want := range []string{
		"sandbox allow-scripts allow-popups;", "default-src 'none'", "connect-src 'none'",
		"form-action 'none'", "base-uri 'none'", "font-src data:",
		"frame-ancestors https://iamhero.dev https://iamhero.page",
	} {
		assert.Contains(t, csp, want)
	}
	for _, bad := range []string{"allow-same-origin", "allow-forms", "allow-top-navigation", "allow-popups-to-escape-sandbox", "unsafe-eval"} {
		assert.NotContains(t, csp, bad)
	}
}

func TestHost_EveryOtherPathIs404WithPolicy(t *testing.T) {
	app := newTestApp(t)
	for _, path := range []string{
		"/", "/healthz", "/ready", "/metrics", "/version", "/static/js/app.js", "/mcp", "/login",
		"/t/HERO-12", "/tasks/abc/pages", "/pages/abc/frame", "/page-uploads/x", "/uploads/x",
		"/p/" + testSlug, "/q/", "/q/short", "/q/" + testSlug + "/", "/q/" + testSlug + "/x",
		"/q/ZZZZZZZZZZZZZZZZZZZZZZ", "/q/" + strings.Repeat("a", 500),
	} {
		resp, _ := get(t, app, "iamhero.page", path, nil)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
		assertLocked(t, resp)
	}
}

func TestHost_OtherMethodsAreRefused(t *testing.T) {
	app := newTestApp(t)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req := httptest.NewRequest(m, "http://iamhero.page/q/"+testSlug, strings.NewReader("x"))
		req.Host = "iamhero.page"
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, m)
		assertLocked(t, reply{StatusCode: resp.StatusCode, Header: resp.Header})
		require.NoError(t, resp.Body.Close())
	}
}

func TestHost_HubHostNeverServesPages(t *testing.T) {
	app := newTestApp(t)
	resp, body := get(t, app, "iamhero.dev", "/q/"+testSlug, nil)
	assert.Equal(t, hubMarker, resp.StatusCode, "on the hub host /q/ falls through to the hub's routes (which have none)")
	assert.NotContains(t, body, "onerror", "page bytes never come from the hub host")
	assert.Empty(t, resp.Header.Get("Content-Security-Policy"), "the pages policy is not the hub's")
}

func TestHost_ForwardedHostCannotSelectTheSite(t *testing.T) {
	app := newTestApp(t)
	resp, _ := get(t, app, "iamhero.dev", "/q/"+testSlug, map[string]string{"X-Forwarded-Host": "iamhero.page"})
	assert.Equal(t, hubMarker, resp.StatusCode, "only the Host header counts")
	resp, _ = get(t, app, "iamhero.page", "/t/HERO-12", map[string]string{"X-Forwarded-Host": "iamhero.dev"})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assertLocked(t, resp)
}

func TestHost_HostWithPortAndCaseMatches(t *testing.T) {
	resp, _ := get(t, newTestApp(t), "IAMHERO.page:443", "/q/"+testSlug, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestHost_DirectOpenShowsReadOnlyWrapper(t *testing.T) {
	resp, body := get(t, newTestApp(t), "iamhero.page", "/q/"+testSlug, map[string]string{"Sec-Fetch-Dest": "document"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assertLocked(t, resp)
	assert.Equal(t, wrapperCSP, resp.Header.Get("Content-Security-Policy"))
	assert.Contains(t, body, "Read-only")
	// The address can be shared outside the account: the banner must not
	// name the task or who published the page.
	assert.NotContains(t, body, "HERO-12", "no task key on a shared page")
	assert.NotContains(t, body, "/t/", "no task link on a shared page")
	assert.Contains(t, body, `src="/q/`+testSlug+`?frame=1"`)
	assert.Contains(t, body, `sandbox="allow-scripts allow-popups"`)
	assert.NotContains(t, body, "allow-same-origin")
	assert.NotContains(t, body, "<script", "the wrapper has no script")
	assert.NotContains(t, body, "<img src=x", "the title is escaped")
	assert.NotContains(t, body, "onerror=alert(1)>", "no live attribute from the title")
}

func TestHost_FrameRequestGetsRawPage(t *testing.T) {
	resp, body := get(t, newTestApp(t), "iamhero.page", "/q/"+testSlug, map[string]string{"Sec-Fetch-Dest": "iframe"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, payloadHTML, body)
}

func TestHost_NotModifiedKeepsPolicy(t *testing.T) {
	resp, _ := get(t, newTestApp(t), "iamhero.page", "/q/"+testSlug, map[string]string{"If-None-Match": `"abc123"`})
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)
	assertLocked(t, resp)
}

func TestHost_RateLimitAnswersWithPolicy(t *testing.T) {
	app := newTestApp(t)
	var last reply
	for i := 0; i < 125; i++ {
		last, _ = get(t, app, "iamhero.page", "/q/"+testSlug, nil)
	}
	assert.Equal(t, http.StatusTooManyRequests, last.StatusCode)
	assertLocked(t, last)
}

func TestHost_TrailingDotAndPortStillMeanThePagesHost(t *testing.T) {
	app := newTestApp(t)
	for _, host := range []string{"iamhero.page.", "iamhero.page.:443", "iamhero.page:3000"} {
		resp, _ := get(t, app, host, "/t/HERO-12", nil)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, host)
		assertLocked(t, resp)
	}
}

type countingSource struct {
	fakeSource
	reads int
}

func (c *countingSource) Bytes(ctx context.Context, p *Page) ([]byte, error) {
	c.reads++
	return c.fakeSource.Bytes(ctx, p)
}

func TestHost_RevalidationDoesNotReadTheBytes(t *testing.T) {
	app := fiber.New()
	src := &countingSource{fakeSource: fakeSource{page: &Page{ID: bson.NewObjectID(), Slug: testSlug, Kind: KindQuestions, SHA256: "abc123"}}}
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin}, src, zap.NewNop())
	resp, _ := get(t, app, "iamhero.page", "/q/"+testSlug, map[string]string{"If-None-Match": `"abc123"`})
	assert.Equal(t, http.StatusNotModified, resp.StatusCode)
	assert.Zero(t, src.reads)
	assert.Equal(t, "Sec-Fetch-Dest", resp.Header.Get("Vary"))
}

// A public page tells visitors where to report abuse, when an address is set;
// without one the line is absent and nothing else changes.
func TestHost_PublicStripShowsAbuseContact(t *testing.T) {
	p := &Page{ID: bson.NewObjectID(), Slug: testSlug, Kind: KindPublic, Title: "shared", SHA256: "abc123"}
	for _, tc := range []struct {
		contact string
		want    bool
	}{{"abuse@example.com", true}, {"", false}} {
		app := fiber.New()
		Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin, AbuseContact: tc.contact}, fakeSource{page: p}, zap.NewNop())
		_, body := get(t, app, "iamhero.page", "/p/"+testSlug, map[string]string{"Sec-Fetch-Dest": "document"})
		assert.Contains(t, body, "Never enter passwords here")
		if tc.want {
			assert.Contains(t, body, `href="mailto:abuse@example.com"`)
			assert.Contains(t, body, "Report abuse")
		} else {
			assert.NotContains(t, body, "Report abuse")
		}
	}
}

// A task page (read-only strip) carries no abuse line: it names no author and
// is not the kind of page that is shared with strangers.
func TestHost_TaskPageStripHasNoAbuseLine(t *testing.T) {
	app := fiber.New()
	p := &Page{ID: bson.NewObjectID(), Slug: testSlug, Kind: KindQuestions, Title: "t", SHA256: "abc123"}
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin, AbuseContact: "abuse@example.com"}, fakeSource{page: p}, zap.NewNop())
	_, body := get(t, app, "iamhero.page", "/q/"+testSlug, map[string]string{"Sec-Fetch-Dest": "document"})
	assert.NotContains(t, body, "Report abuse")
}

// A browser that sends no Sec-Fetch-Dest (old Safari) opening the address in
// a tab asks for HTML: it must get the wrapper, and the wrapper's frame, which
// carries the mark, must get the raw page, not a wrapper inside a wrapper.
func TestHost_NoFetchMetadata_TabGetsWrapperFrameGetsPage(t *testing.T) {
	app := newTestApp(t)
	accept := map[string]string{"Accept": "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8"}
	resp, body := get(t, app, "iamhero.page", "/q/"+testSlug, accept)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assertLocked(t, resp)
	assert.Equal(t, wrapperCSP, resp.Header.Get("Content-Security-Policy"))
	assert.Contains(t, body, "Read-only")
	assert.Contains(t, body, `src="/q/`+testSlug+`?frame=1"`)

	resp, body = get(t, app, "iamhero.page", "/q/"+testSlug+"?frame=1", accept)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assertLocked(t, resp)
	assert.NotEqual(t, wrapperCSP, resp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, payloadHTML, body, "the frame gets the page itself")

	// No Accept for HTML (a script, curl): the page, as before.
	_, body = get(t, app, "iamhero.page", "/q/"+testSlug, map[string]string{"Accept": "application/json"})
	assert.Equal(t, payloadHTML, body)
}

// A browser that does send Sec-Fetch-Dest is decided by it alone: the mark
// must not let a visitor open the page in a tab without the banner.
func TestHost_FrameMarkDoesNotStripTheBannerInModernBrowsers(t *testing.T) {
	resp, body := get(t, newTestApp(t), "iamhero.page", "/q/"+testSlug+"?frame=1", map[string]string{"Sec-Fetch-Dest": "document", "Accept": "text/html"})
	assert.Equal(t, wrapperCSP, resp.Header.Get("Content-Security-Policy"))
	assert.Contains(t, body, "Read-only")

	resp, body = get(t, newTestApp(t), "iamhero.page", "/q/"+testSlug, map[string]string{"Sec-Fetch-Dest": "iframe", "Accept": "text/html"})
	assert.NotEqual(t, wrapperCSP, resp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, payloadHTML, body)
}

// The hub's own embeds carry the mark too, or an old browser would be handed
// the wrapper inside the hub's frame. The address people copy has no mark.
func TestFrameURL_CarriesTheMarkPublicURLDoesNot(t *testing.T) {
	p := &Page{Slug: testSlug, Kind: KindQuestions}
	assert.Equal(t, testPagesOrigin+"/q/"+testSlug, PublicURL(testPagesOrigin, p))
	assert.Equal(t, testPagesOrigin+"/q/"+testSlug+"?frame=1", FrameURL(testPagesOrigin, p))
	p.Kind = KindPublic
	assert.Equal(t, testPagesOrigin+"/p/"+testSlug+"?frame=1", FrameURL(testPagesOrigin, p))
}
