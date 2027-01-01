package vaultfiles

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-129: [[wikilinks]] in a previewed note open the linked notes in
// one-file sessions bound to the same IP and ending with the opening one.
func TestWikilinks_FollowLinkedNotesOnly(t *testing.T) {
	f := newFx(t)
	page := f.open(t, "wiki/a.md", "text/html")
	body := page.Body.String()
	hrefs := regexp.MustCompile(`href="(/v/[^"]+)"`).FindAllStringSubmatch(body, -1)
	require.Len(t, hrefs, 2, "b and deep/c are links: %s", body)
	assert.Contains(t, body, `<img src="/v/`, "image embed")
	assert.Contains(t, body, "missing note", "unresolved: plain text")
	assert.NotContains(t, body, "[[missing note]]")
	assert.Contains(t, body, "<code>[[code]]</code>", "inline code untouched")
	assert.Contains(t, body, "[[fenced]]", "code block untouched")
	assert.NotContains(t, body, "<script>", "alias is escaped")
	assert.Contains(t, body, ".env", "denied name stays text")
	assert.Equal(t, 2, strings.Count(body, `href="/v/`))

	b := f.get(t, html.UnescapeString(hrefs[0][1]), "*/*")
	require.Equal(t, http.StatusOK, b.Code)
	assert.Equal(t, "# B\nback to [[a]]", b.Body.String(), "nearest b.md (same folder) wins")

	sess := strings.Split(html.UnescapeString(hrefs[0][1]), "/")[2]
	_, exp, ok := f.srv.sess.check(sess, "203.0.113.7", f.now)
	require.True(t, ok)
	assert.Equal(t, f.now.Add(sessionTTL).Unix(), exp, "same end as the opening session, not extended")

	req := httptest.NewRequest(http.MethodGet, html.UnescapeString(hrefs[0][1]), nil)
	req.RemoteAddr = "198.51.100.1:1"
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code, "another network")
}
