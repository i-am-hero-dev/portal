package vaultfiles

import (
	"errors"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/pkg/markdown"
	"iamhero.dev/pkg/vaultlink"
)

// maxPreviewBytes: bigger .md files are sent raw, not rendered.
const maxPreviewBytes = 4 << 20

// activeCSP is the policy of an HTML page: it may run scripts (vault notes
// use them), but in a sandbox without same-origin, and with no network of its
// own: connect-src is none and every other fetch is limited to this origin or
// inline/data/blob. A script can read its own location, which carries the
// session URL, so it must not be able to send it out by fetch, image, font or
// stylesheet requests (HERO-347). Navigating away stays possible: CSP cannot
// block it, so the session lifetime and the no-referrer header remain the
// limit. It is NOT set on video, audio, images and PDF: measured on the
// SFTPGo spike, the sandbox breaks Chrome's video player.
const activeCSP = "default-src 'self' 'unsafe-inline' data: blob:; connect-src 'none'; frame-ancestors 'none'; " +
	"sandbox allow-scripts allow-popups allow-downloads allow-forms"

// inertCSP is for SVG, XML and unknown types: no scripts at all, they are
// shown as static content.
const inertCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'none'; sandbox"

// cspFor picks the policy for an active (non-passive) content type.
func cspFor(ctype string) string {
	if strings.HasPrefix(ctype, "text/html") || strings.HasPrefix(ctype, "application/xhtml") {
		return activeCSP
	}
	return inertCSP
}

// passive types play or display without running page code.
func passive(ctype string) bool {
	return strings.HasPrefix(ctype, "video/") || strings.HasPrefix(ctype, "audio/") ||
		(strings.HasPrefix(ctype, "image/") && !strings.HasPrefix(ctype, "image/svg")) ||
		ctype == "application/pdf" || strings.HasPrefix(ctype, "text/plain") ||
		strings.HasPrefix(ctype, "text/markdown") || strings.HasPrefix(ctype, "text/csv") ||
		ctype == "application/json"
}

func contentType(p string) string {
	ext := strings.ToLower(path.Ext(p))
	if ext == ".md" || ext == ".markdown" {
		return "text/markdown; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

// serveFile sends one file from the vault. Files are opened only through
// os.Root, so neither ".." nor a symlink can leave the vault directory;
// CleanPath additionally refuses secrets and sync folders.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, p string, vw viewer) {
	if _, err := vaultlink.CleanPath(p); err != nil {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(s.cfg.Root)
	if err != nil {
		s.log.Error("open vault root", zap.Error(err))
		http.Error(w, "vault is not readable", http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = root.Close() }()
	if hasSymlink(root, p) {
		http.NotFound(w, r)
		return
	}
	f, err := root.Open(p)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.log.Debug("refused file", zap.String("path", p), zap.Error(err))
		}
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer") // the URL carries the session
	ctype := contentType(p)
	if strings.HasPrefix(ctype, "text/markdown") && wantsPage(r) && st.Size() <= maxPreviewBytes {
		s.previewMarkdown(w, f, p, vw)
		return
	}
	h.Set("Content-Type", ctype)
	if !passive(ctype) {
		h.Set("Content-Security-Policy", cspFor(ctype))
	}
	http.ServeContent(w, r, path.Base(p), st.ModTime(), f)
}

// wantsPage: a browser (Accept has text/html) gets a rendered preview;
// curl and agents (Accept */*) get the raw file; ?raw=1 forces raw.
func wantsPage(r *http.Request) bool {
	return r.URL.Query().Get("raw") != "1" && strings.Contains(r.Header.Get("Accept"), "text/html")
}

var previewPage = template.Must(template.New("p").Parse(`<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><title>{{.Name}}</title>
<style>
:root{--bg:#fbf9f4;--fg:#1f1d1a;--mut:#6b665d;--ln:#d9d4c7;--code:#f0ece2;--a:#b4471d}
@media (prefers-color-scheme:dark){:root{--bg:#121212;--fg:#d8d4cc;--mut:#8f8a80;--ln:#2e2c29;--code:#1c1b19;--a:#e8875a}}
body{font:15px/1.6 ui-monospace,Menlo,monospace;max-width:860px;margin:0 auto;padding:0 16px 32px;background:var(--bg);color:var(--fg);overflow-wrap:anywhere}
header{display:flex;gap:12px;align-items:baseline;justify-content:space-between;border-bottom:1px solid var(--ln);padding:10px 0;margin-bottom:8px;color:var(--mut);font-size:12px}
header b{color:var(--fg);font-weight:600;overflow-wrap:anywhere}
a{color:var(--a)}pre,code{background:var(--code)}pre{padding:10px;overflow:auto}
table{border-collapse:collapse;display:block;overflow-x:auto;max-width:100%}td,th{border:1px solid var(--ln);padding:4px 8px}
img{max-width:100%;height:auto}blockquote{margin:0;padding-left:12px;border-left:3px solid var(--ln);color:var(--mut)}
</style></head>
<body><header><b>{{.Name}}</b><a href="?raw=1">view raw</a></header>{{.Body}}</body></html>`))

// previewMarkdown renders .md with pkg/markdown (raw HTML dropped, dangerous
// links removed) in a sandboxed page without scripts.
func (s *Server) previewMarkdown(w http.ResponseWriter, f io.Reader, p string, vw viewer) {
	name := path.Base(p)
	src, err := io.ReadAll(io.LimitReader(f, maxPreviewBytes))
	if err != nil {
		http.Error(w, "read failed", http.StatusInternalServerError)
		return
	}
	body, err := markdown.RenderToHTML(s.linkWikilinks(stripFrontMatter(string(src)), p, vw))
	if err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox allow-popups")
	if err := previewPage.Execute(w, struct {
		Name string
		Body template.HTML
	}{name, body}); err != nil {
		s.log.Debug("write preview", zap.Error(err))
	}
}

// hasSymlink reports whether any part of p is a symlink. os.Root keeps links
// inside the vault, but a link inside it can still point at a denied name
// (notes/x.md -> ../.env), which CleanPath never sees; so links are not
// followed at all. A missing part is not a link: Open reports it.
func hasSymlink(root *os.Root, p string) bool {
	parts := strings.Split(p, "/")
	for i := range parts {
		st, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err != nil {
			return false
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// stripFrontMatter drops a leading YAML block (--- … ---) that Obsidian
// notes start with: markdown would render it as a big heading. The raw view
// keeps it.
func stripFrontMatter(src string) string {
	rest, ok := strings.CutPrefix(strings.TrimPrefix(src, "\ufeff"), "---\n")
	if !ok {
		return src
	}
	if i := strings.Index(rest, "\n---\n"); i >= 0 {
		return rest[i+5:]
	}
	if strings.HasSuffix(rest, "\n---") {
		return ""
	}
	return src
}
