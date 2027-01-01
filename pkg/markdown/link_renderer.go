package markdown

import (
	"net/url"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// externalLinkRenderer adds target="_blank" rel="noopener noreferrer" to
// links to other sites (including GFM autolinks) so they open in a new tab.
// This prevents phishing via window.opener and keeps the app's tab active.
// Same-site paths open in place, unless newTab is set.
type externalLinkRenderer struct{ newTab bool }

// RegisterFuncs registers rendering functions for both markdown links and
// GFM autolinks so all clickable URLs get the external link attributes.
func (r *externalLinkRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindLink, r.renderLink)
	reg.Register(ast.KindAutoLink, r.renderAutolink)
}

// renderLink writes an <a> tag with target="_blank" and rel="noopener noreferrer".
// Title is HTML-escaped to prevent attribute injection XSS (goldmark's default
// renderer uses RawWrite which escapes; we must do the same).
func (r *externalLinkRenderer) renderLink(
	w util.BufWriter, _ []byte, node ast.Node, entering bool,
) (ast.WalkStatus, error) {
	n, ok := node.(*ast.Link)
	if !ok {
		return ast.WalkContinue, nil
	}
	if entering {
		_, _ = w.WriteString("<a href=\"")
		// Resolve backslash escapes and character references first: the
		// check must see what the browser will see (HERO-326).
		dest := util.URLEscape(n.Destination, true)
		if !unsafeDest(dest) {
			_, _ = w.Write(util.EscapeHTML(dest))
		}
		_ = w.WriteByte('"')
		if n.Title != nil {
			_, _ = w.WriteString(` title="`)
			_, _ = w.Write(util.EscapeHTML(n.Title))
			_ = w.WriteByte('"')
		}
		// A path on the same site ("/tasks/…", a files-proxy "/v/…" note) is a
		// page of this site: it opens in place, like task keys. Everything
		// else (other hosts, "//host") leaves in a new tab.
		if r.newTab || !sameSitePath(dest) {
			_, _ = w.WriteString(` target="_blank" rel="noopener noreferrer"`)
		}
		_ = w.WriteByte('>')
	} else {
		_, _ = w.WriteString("</a>")
	}
	return ast.WalkContinue, nil
}

// renderAutolink writes a GFM autolink <a> tag with external link attributes.
// Autolinks are bare URLs (e.g., https://example.com) auto-detected by GFM.
// The source parameter is required because AutoLink.URL() reads from the
// original markdown source bytes to reconstruct the URL.
func (r *externalLinkRenderer) renderAutolink(
	w util.BufWriter, source []byte, node ast.Node, entering bool,
) (ast.WalkStatus, error) {
	n, ok := node.(*ast.AutoLink)
	if !ok {
		return ast.WalkContinue, nil
	}
	link := util.URLEscape(n.URL(source), true)
	// A dangerous URL (javascript:, data:…) is dropped entirely, text too,
	// so nothing that looks like a link to it reaches the page.
	if unsafeDest(link) {
		return ast.WalkSkipChildren, nil
	}
	if entering {
		_, _ = w.WriteString("<a href=\"")
		_, _ = w.Write(util.EscapeHTML(util.URLEscape(link, true)))
		_, _ = w.WriteString(`" target="_blank" rel="noopener noreferrer">`)
		// An AutoLink has no child text nodes: its visible text is its
		// label, which must be written here or the link renders empty.
		_, _ = w.Write(util.EscapeHTML(n.Label(source)))
	} else {
		_, _ = w.WriteString("</a>")
	}
	return ast.WalkContinue, nil
}

// sameSitePath reports whether dest is a path on the current site: starts
// with one "/" (not "//host", which is another site).
func sameSitePath(dest []byte) bool {
	return len(dest) > 0 && dest[0] == '/' && (len(dest) == 1 || (dest[1] != '/' && dest[1] != '\\'))
}

// unsafeDest reports a destination that must not become an href. It works on
// the RESOLVED destination (see renderLink) and is an allowlist: a URL with a
// scheme is accepted only for http, https, mailto and
// obsidian://open?vault=V&file=F (other obsidian actions such as new or
// hook-get-address write into the owner's vault when clicked; HERO-265).
// Scheme-less URLs (paths, "#frag", "?q", "docs/a.md") are accepted. Any
// ASCII control character rejects the URL: browsers strip tab/CR/LF inside a
// scheme, so "java\tscript:" would otherwise slip past.
func unsafeDest(dest []byte) bool {
	for _, c := range dest {
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	s := strings.TrimSpace(string(dest))
	// The scheme ends at the first ':' that comes before any of / ? #.
	end := strings.IndexAny(s, "/?#:")
	if end < 0 || s[end] != ':' {
		return false
	}
	switch strings.ToLower(s[:end]) {
	case "http", "https", "mailto":
		return false
	case "obsidian":
		u, err := url.Parse(s)
		if err != nil {
			return true
		}
		q := u.Query()
		return u.Host != "open" || q.Get("vault") == "" || q.Get("file") == ""
	}
	return true
}
