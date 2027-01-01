package vaultfiles

import (
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"iamhero.dev/pkg/vaultlink"
)

// Wikilinks (HERO-129, owner decision): a note's [[other note]] opens in the
// same viewing session's terms: the proxy resolves the target like Obsidian
// and mints a one-file session for it, bound to the same IP and ending with
// the current session. So a task link opens that note and whatever it (and
// the notes it leads to) links, never anything else, and never for longer.

// noteIndex maps a lower-case file name to its vault paths, for resolving
// [[name]]. Rebuilt with the file count (every 10 heartbeats).
type noteIndex struct {
	mu     sync.RWMutex
	byName map[string][]string
}

// scanVault walks root once: it counts regular files (-1 when root is
// unreadable) and indexes them by name. Dot folders are skipped (.obsidian,
// .git, .stversions); denied names never enter the index.
func scanVault(root string) (n int, byName map[string][]string) {
	byName = map[string][]string{}
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable subfolder does not make the vault unhealthy
		}
		if d.IsDir() && p != "." && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		n++
		if _, err := vaultlink.CleanPath(p); err == nil {
			k := strings.ToLower(d.Name())
			byName[k] = append(byName[k], p)
		}
		return nil
	})
	if err != nil {
		return -1, nil
	}
	return n, byName
}

func (x *noteIndex) set(byName map[string][]string) {
	if byName == nil {
		return
	}
	x.mu.Lock()
	x.byName = byName
	x.mu.Unlock()
}

// resolve finds the file a wikilink target names, as Obsidian does: by file
// name anywhere in the vault (".md" implied when there is no extension), or
// by a path suffix when the target has folders. Several matches: one in the
// linking note's folder wins, then the shortest path.
func (x *noteIndex) resolve(target, from string) (string, bool) {
	if x == nil {
		return "", false
	}
	t := strings.Trim(strings.TrimSpace(target), "/")
	if path.Ext(t) == "" {
		t += ".md"
	}
	x.mu.RLock()
	cands := x.byName[strings.ToLower(path.Base(t))]
	x.mu.RUnlock()
	lt := strings.ToLower(t)
	var ok []string
	for _, c := range cands {
		lc := strings.ToLower(c)
		if lc == lt || strings.HasSuffix(lc, "/"+lt) {
			ok = append(ok, c)
		}
	}
	if len(ok) == 0 {
		return "", false
	}
	dir := path.Dir(from)
	sort.Slice(ok, func(i, j int) bool {
		di, dj := path.Dir(ok[i]) == dir, path.Dir(ok[j]) == dir
		if di != dj {
			return di
		}
		if len(ok[i]) != len(ok[j]) {
			return len(ok[i]) < len(ok[j])
		}
		return ok[i] < ok[j]
	})
	return ok[0], true
}

// wikiRe matches [[target#heading|alias]] and ![[embed]].
var wikiRe = regexp.MustCompile(`(!?)\[\[([^\[\]\n|#^]+)(?:[#^][^\[\]\n|]*)?(?:\|([^\[\]\n]*))?\]\]`)

var imageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".avif": true}

// linkWikilinks rewrites wikilinks in a note (path from) into markdown links
// to one-file sessions. Code blocks and inline code are left as written.
// An unresolved link becomes its plain text.
func (s *Server) linkWikilinks(src, from string, vw viewer) string {
	if !strings.Contains(src, "[[") {
		return src
	}
	lines := strings.Split(src, "\n")
	fenced := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") || strings.HasPrefix(strings.TrimSpace(line), "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || !strings.Contains(line, "[[") {
			continue
		}
		parts := strings.Split(line, "`") // odd parts are inline code
		for j := 0; j < len(parts); j += 2 {
			parts[j] = wikiRe.ReplaceAllStringFunc(parts[j], func(m string) string { return s.wikiLink(m, from, vw) })
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}

func (s *Server) wikiLink(m, from string, vw viewer) string {
	g := wikiRe.FindStringSubmatch(m)
	embed, target, alias := g[1] == "!", strings.TrimSpace(g[2]), strings.TrimSpace(g[3])
	if alias == "" {
		alias = path.Base(target)
	}
	text := mdEscape(alias)
	p, ok := s.notes.resolve(target, from)
	if !ok {
		return text
	}
	if _, err := vaultlink.CleanPath(p); err != nil {
		return text
	}
	href := "/v/" + s.sess.makeUntil(scopeFile+p, vw.ip, vw.exp) + "/" + url.PathEscape(path.Base(p))
	if embed && imageExt[strings.ToLower(path.Ext(p))] {
		return "![" + text + "](" + href + ")"
	}
	return "[" + text + "](" + href + ")"
}

// mdEscape keeps link text from breaking out of the [text] part.
func mdEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, `*`, `\*`, `_`, `\_`, "`", "\\`", `<`, `\<`).Replace(s)
}
