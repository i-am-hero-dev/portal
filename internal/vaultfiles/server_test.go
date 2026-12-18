package vaultfiles

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
	"iamhero.dev/pkg/vaultlink"
)

type fx struct {
	srv  *Server
	h    http.Handler
	priv ed25519.PrivateKey
	root string
	now  time.Time
	n    int
}

func newFx(t *testing.T) *fx {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"notes/план.md":     "# План\n\n<img src=x onerror=alert(1)>\n<script>alert(1)</script>\n[x](javascript:alert(1))\n",
		"report.html":       "<html><script>localStorage.x=1</script></html>",
		"site/index.html":   "<html><img src=\"assets/a.png\"></html>",
		"site/assets/a.png": "png",
		"site/.env":         "SECRET=1",
		"secret.md":         "outside the site folder",
		"wiki/a.md":         "# A\n[[b]] and [[deep/c|the C <script>]] ![[pic.png]] [[missing note]] `[[code]]` [[.env]]\n```\n[[fenced]]\n```\n",
		"wiki/b.md":         "# B\nback to [[a]]",
		"wiki/deep/c.md":    "# C",
		"other/b.md":        "# other B, farther away",
		"wiki/pic.png":      "png",
		"pic.svg":           "<svg xmlns='http://www.w3.org/2000/svg'/>",
		"clip.mp4":          strings.Repeat("v", 1000),
		"img.png":           "png",
		"doc.pdf":           "%PDF",
		".env":              "SECRET=1",
		"a/.env.local":      "SECRET=1",
		".stversions/x.md":  "old",
	}
	for p, body := range files {
		full := filepath.Join(root, p)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o600))
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outside, []byte("outside"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "escape.txt")))
	require.NoError(t, os.Symlink("../.env", filepath.Join(root, "notes", "env-link.md")))
	require.NoError(t, os.Symlink("../notes", filepath.Join(root, "site", "linked")))

	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	ks := &keyset{}
	ks.set(map[string]string{"k1": base64.StdEncoding.EncodeToString(pub)})
	now := utc.Now()
	s := &Server{cfg: Config{Root: root}, vaultID: "v1", keys: ks, sess: sessions{key: []byte(strings.Repeat("k", 32))}, usage: &usageQueue{}, notes: &noteIndex{}, log: zap.NewNop()}
	_, byName := scanVault(root)
	s.notes.set(byName)
	f := &fx{srv: s, h: s.Handler(), priv: priv, root: root, now: now}
	s.now = func() time.Time { return f.now }
	return f
}

func (f *fx) token(t *testing.T, aud, p, jti string) string {
	t.Helper()
	tok, err := vaultlink.Sign(vaultlink.Claims{Aud: aud, Kid: "k1", Path: p, Exp: f.now.Add(vaultlink.TTL).Unix(), JTI: jti, Task: "HERO-1", User: "u1"}, f.priv)
	require.NoError(t, err)
	return tok
}

func (f *fx) get(t *testing.T, url, accept string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.RemoteAddr = "203.0.113.7:5555"
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

// open spends a link and follows the redirect once.
func (f *fx) open(t *testing.T, p, accept string) *httptest.ResponseRecorder {
	t.Helper()
	f.n++
	w := f.get(t, "/f/"+f.token(t, "v1", p, "j-"+p+strconv.Itoa(f.n)), accept)
	require.Equal(t, http.StatusFound, w.Code, w.Body.String())
	return f.get(t, w.Header().Get("Location"), accept)
}

func TestLink_Statuses(t *testing.T) {
	f := newFx(t)
	tok := f.token(t, "v1", "img.png", "j1")
	assert.Equal(t, http.StatusFound, f.get(t, "/f/"+tok, "").Code)
	assert.Equal(t, http.StatusGone, f.get(t, "/f/"+tok, "").Code, "second use")
	assert.Equal(t, http.StatusNotFound, f.get(t, "/f/"+f.token(t, "other-vault", "img.png", "j2"), "").Code, "aud of another vault")
	assert.Equal(t, http.StatusNotFound, f.get(t, "/f/garbage.x", "").Code)
	_, otherPriv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	forged, err := vaultlink.Sign(vaultlink.Claims{Aud: "v1", Kid: "k1", Path: "img.png", Exp: f.now.Add(time.Minute).Unix(), JTI: "j3"}, otherPriv)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, f.get(t, "/f/"+forged, "").Code, "bad signature")
	unknownKid, err := vaultlink.Sign(vaultlink.Claims{Aud: "v1", Kid: "k9", Path: "img.png", Exp: f.now.Add(time.Minute).Unix(), JTI: "j4"}, f.priv)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, f.get(t, "/f/"+unknownKid, "").Code, "unknown kid")
	late := f.token(t, "v1", "img.png", "j5")
	f.now = f.now.Add(vaultlink.TTL)
	assert.Equal(t, http.StatusForbidden, f.get(t, "/f/"+late, "").Code, "expired")
	assert.Len(t, f.srv.usage.take(100), 2, "only uses of verified links are reported (302, 410)")
}

func TestSession_ManyRangeRequestsSameIPOnly(t *testing.T) {
	f := newFx(t)
	w := f.get(t, "/f/"+f.token(t, "v1", "clip.mp4", "j1"), "")
	loc := w.Header().Get("Location")
	require.True(t, strings.HasSuffix(loc, "/clip.mp4"), loc)
	for range 5 { // a player sends many requests: the session is not counted
		req := httptest.NewRequest(http.MethodGet, loc, nil)
		req.RemoteAddr = "203.0.113.7:1"
		req.Header.Set("Range", "bytes=10-19")
		rw := httptest.NewRecorder()
		f.h.ServeHTTP(rw, req)
		require.Equal(t, http.StatusPartialContent, rw.Code)
		assert.Equal(t, "bytes 10-19/1000", rw.Header().Get("Content-Range"))
		assert.Empty(t, rw.Header().Get("Content-Security-Policy"), "no sandbox on video")
	}
	req := httptest.NewRequest(http.MethodGet, loc, nil)
	req.RemoteAddr = "198.51.100.1:1"
	rw := httptest.NewRecorder()
	f.h.ServeHTTP(rw, req)
	assert.Equal(t, http.StatusForbidden, rw.Code, "another IP")

	sess := strings.Split(loc, "/")[2]
	other := f.srv.sess.make(scopeFile+"img.png", "203.0.113.7", f.now)
	assert.Equal(t, http.StatusForbidden, f.get(t, "/v/"+sess[:len(sess)-2]+"xx/clip.mp4", "").Code, "tampered")
	assert.Equal(t, http.StatusOK, f.get(t, "/v/"+other+"/whatever", "").Code, "the name segment is cosmetic")
	f.now = f.now.Add(sessionTTL)
	assert.Equal(t, http.StatusForbidden, f.get(t, loc, "").Code, "expired session")
}

func TestServe_Sandbox(t *testing.T) {
	f := newFx(t)
	for _, p := range []string{"report.html", "pic.svg"} {
		assert.Contains(t, f.open(t, p, "").Header().Get("Content-Security-Policy"), "sandbox", p)
	}
	// HERO-347: no network for scripts in HTML, no scripts at all in SVG.
	html := f.open(t, "report.html", "").Header().Get("Content-Security-Policy")
	assert.Contains(t, html, "connect-src 'none'")
	assert.Contains(t, html, "default-src 'self'")
	svg := f.open(t, "pic.svg", "").Header().Get("Content-Security-Policy")
	assert.NotContains(t, svg, "allow-scripts")
	assert.Contains(t, svg, "default-src 'none'")
	for _, p := range []string{"clip.mp4", "img.png", "doc.pdf"} {
		w := f.open(t, p, "text/html")
		assert.Equal(t, http.StatusOK, w.Code, p)
		assert.Empty(t, w.Header().Get("Content-Security-Policy"), p)
		assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		assert.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
	}
}

func TestServe_MarkdownPreviewForBrowsersRawForAgents(t *testing.T) {
	f := newFx(t)
	page := f.open(t, "notes/план.md", "text/html,application/xhtml+xml")
	assert.Equal(t, "text/html; charset=utf-8", page.Header().Get("Content-Type"))
	assert.Contains(t, page.Header().Get("Content-Security-Policy"), "sandbox")
	body := page.Body.String()
	assert.Contains(t, body, "<h1")
	for _, bad := range []string{"<img src=x", "<script>alert", `href="javascript:`} {
		assert.NotContains(t, body, bad)
	}
	raw := f.open(t, "notes/план.md", "*/*")
	assert.Equal(t, "text/markdown; charset=utf-8", raw.Header().Get("Content-Type"))
	assert.True(t, strings.HasPrefix(raw.Body.String(), "# План"))

	w := f.get(t, "/f/"+f.token(t, "v1", "notes/план.md", "jr")+"?raw=1", "text/html")
	forced := f.get(t, w.Header().Get("Location"), "text/html")
	assert.Equal(t, "text/markdown; charset=utf-8", forced.Header().Get("Content-Type"), "?raw=1 survives the redirect")
}

func TestServe_PathSafety(t *testing.T) {
	f := newFx(t)
	for _, p := range []string{"escape.txt", "notes", "missing.md", "notes/env-link.md", "site/linked/план.md"} {
		assert.Equal(t, http.StatusNotFound, f.open(t, p, "").Code, p)
	}
	// Denied names cannot even be signed; a session forged past the hub's
	// check is still refused by the proxy.
	for _, p := range []string{".env", "a/.env.local", ".stversions/x.md", "../etc/passwd", "/etc/passwd"} {
		sess := f.srv.sess.make(scopeFile+p, "203.0.113.7", f.now)
		assert.Equal(t, http.StatusNotFound, f.get(t, "/v/"+sess+"/x", "").Code, p)
	}
}

func TestClientIP_TrustsForwardedOnlyFromProxy(t *testing.T) {
	f := newFx(t)
	nets, err := ParseCIDRs("127.0.0.1, 10.0.0.0/8")
	require.NoError(t, err)
	f.srv.cfg.TrustedProxies = nets
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.9")
	req.RemoteAddr = "127.0.0.1:9"
	assert.Equal(t, "203.0.113.9", f.srv.clientIP(req))
	req.RemoteAddr = "198.51.100.5:9"
	assert.Equal(t, "198.51.100.5", f.srv.clientIP(req), "spoofed header from the internet is ignored")
}

// HERO-124: an HTML page in a folder opens that folder, so its relative
// files load; nothing outside the folder, no denied names, and a page in
// the vault root opens only itself.
func TestSession_HTMLPageOpensItsFolder(t *testing.T) {
	f := newFx(t)
	w := f.get(t, "/f/"+f.token(t, "v1", "site/index.html", "jsite"), "text/html")
	require.Equal(t, http.StatusFound, w.Code)
	loc := w.Header().Get("Location")
	require.True(t, strings.HasSuffix(loc, "/index.html"), loc)
	base := strings.TrimSuffix(loc, "index.html")
	assert.Equal(t, http.StatusOK, f.get(t, loc, "text/html").Code)
	asset := f.get(t, base+"assets/a.png", "")
	assert.Equal(t, http.StatusOK, asset.Code, "relative asset loads")
	assert.Equal(t, "png", asset.Body.String())
	assert.Equal(t, http.StatusNotFound, f.get(t, base+"..%2Fsecret.md", "").Code, "cannot climb out")
	assert.Equal(t, http.StatusNotFound, f.get(t, base+"assets/..%2F..%2Fsecret.md", "").Code)
	assert.Equal(t, http.StatusNotFound, f.get(t, base+".env", "").Code, "deny list still applies")

	w = f.get(t, "/f/"+f.token(t, "v1", "report.html", "jroot"), "")
	rootBase := strings.TrimSuffix(w.Header().Get("Location"), "report.html")
	got := f.get(t, rootBase+"img.png", "")
	assert.Equal(t, "<html><script>localStorage.x=1</script></html>", got.Body.String(), "a root page session is one file: any tail serves the page itself, never img.png")
}

func TestStripFrontMatter(t *testing.T) {
	assert.Equal(t, "# T\n", stripFrontMatter("---\ntags: [a]\ncreated: 2026\n---\n# T\n"))
	assert.Equal(t, "no front matter\n---\nx", stripFrontMatter("no front matter\n---\nx"))
	assert.Equal(t, "---\nunclosed", stripFrontMatter("---\nunclosed"))
}
