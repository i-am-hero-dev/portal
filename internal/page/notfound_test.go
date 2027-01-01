package page

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A person with a dead link reads what happened; the answer is the same bytes
// for an address that never existed, a page of the other kind and the root, so
// it does not tell whether a page was there.
func TestHost_DeadLinkIsAReadablePageInABrowser(t *testing.T) {
	app := newTestApp(t)
	browser := map[string]string{"Accept": "text/html,application/xhtml+xml,*/*;q=0.8", "Sec-Fetch-Dest": "document"}
	var first string
	for _, path := range []string{"/q/ZZZZZZZZZZZZZZZZZZZZZZ", "/p/" + testSlug, "/q/short", "/"} {
		resp, body := get(t, app, "iamhero.page", path, browser)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
		assertLocked(t, resp)
		assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), path)
		assert.Equal(t, "noindex", resp.Header.Get("X-Robots-Tag"), path)
		assert.Equal(t, notFoundPageCSP, resp.Header.Get("Content-Security-Policy"), path)
		assert.Contains(t, resp.Header.Get("Content-Type"), "text/html", path)
		if first == "" {
			first = body
		}
		assert.Equal(t, first, body, path)
	}
	assert.Contains(t, first, "This page is not here")
	assert.Contains(t, first, "width=device-width")
	assert.NotContains(t, first, "HERO-12")
	assert.NotContains(t, strings.ToLower(first), "<script")

	for _, accept := range []string{"", "*/*", "text/plain, text/html;q=0", "text/html; q=0.0", "text/htmlx", "application/json"} {
		resp, body := get(t, app, "iamhero.page", "/q/short", map[string]string{"Accept": accept})
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, accept)
		assert.Contains(t, resp.Header.Get("Content-Type"), "text/plain", accept)
		assert.Equal(t, "not found", body, accept)
	}
	for _, accept := range []string{"text/html", "TEXT/HTML;q=0.1", "application/json, text/html;level=1;q=0.5"} {
		_, body := get(t, app, "iamhero.page", "/q/short", map[string]string{"Accept": accept})
		assert.Equal(t, first, body, accept)
	}
}
