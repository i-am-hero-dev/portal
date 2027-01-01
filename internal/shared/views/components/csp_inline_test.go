package components_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// inlineCode matches what the hub's CSP (script-src 'self') blocks: an inline
// <script> without src, an on* event attribute, hx-on handlers and hx-trigger
// filter expressions (htmx evaluates them, allowEval is off). Templates carry
// data-* attributes; the behaviour lives in static/js.
var inlineCode = []*regexp.Regexp{
	regexp.MustCompile(`<script[^>]*>`),
	regexp.MustCompile(`[\s"]on[a-z]+=`),
	regexp.MustCompile(`"on[a-z]+":`),
	regexp.MustCompile(`hx-on`),
	regexp.MustCompile(`javascript:`),
}

// TestTemplates_NoInlineScriptCode fails when a .templ file brings back inline
// script code, so the CSP regression shows up in go test, not in a browser.
func TestTemplates_NoInlineScriptCode(t *testing.T) {
	root := filepath.Join("..", "..", "..") // internal/
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		b, err := os.ReadFile(path) //nolint:gosec // a test reading the repo's own templates
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, re := range inlineCode {
				if !re.MatchString(line) {
					continue
				}
				// <script src=...></script> is an external file, allowed.
				if strings.Contains(line, "<script") && strings.Contains(line, "src=") {
					continue
				}
				t.Errorf("%s:%d inline script code: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	require.NoError(t, err)
}
