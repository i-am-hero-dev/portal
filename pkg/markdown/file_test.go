package markdown

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderToHTML_ForFile(t *testing.T) {
	at := func(dest string) (string, bool) {
		if strings.Contains(dest, "://") || strings.HasPrefix(dest, "javascript:") {
			return "", false
		}
		return "https://example.com/doc/" + dest, true
	}
	for in, want := range map[string]string{
		"# Plan":                         "<h3>Plan</h3>",
		"## Plan":                        "<h4>Plan</h4>",
		"[a](b.md)":                      `<a href="https://example.com/doc/b.md" target="_blank" rel="noopener noreferrer">a</a>`,
		"[a](/today)":                    `<a href="https://example.com/doc//today" target="_blank" rel="noopener noreferrer">a</a>`,
		"[a](https://acme.test/x)":       `<a href="https://acme.test/x" target="_blank" rel="noopener noreferrer">a</a>`,
		"[a](javascript:alert(1))":       `<a href="" target="_blank" rel="noopener noreferrer">a</a>`,
		"![flow](f.png)":                 `<a href="https://example.com/doc/f.png" target="_blank" rel="noopener noreferrer">flow</a>`,
		"![](f.png)":                     `>picture</a>`,
		"[![flow](f.png)](b.md)":         `<a href="https://example.com/doc/b.md" target="_blank" rel="noopener noreferrer">flow</a>`,
		"see DEMO-1":                     `href="/t/DEMO-1"`,
		"<script>alert(1)</script>\n\nx": "<p>x</p>",
	} {
		out, err := RenderToHTML(in, ForFile(1<<10, at))
		require.NoError(t, err)
		assert.Contains(t, string(out), want, in)
		assert.NotContains(t, string(out), "<script")
	}
}

// A small source cannot become a page that takes the server or the browser down.
func TestRenderToHTML_ForFile_BoundsTheResult(t *testing.T) {
	keep := func(string) (string, bool) { return "", false }
	table := strings.Repeat("|x", 1000) + "\n" + strings.Repeat("|-", 1000) + "\n" + strings.Repeat("|x\n", 20_000)
	for name, in := range map[string]string{"table": table, "quotes": strings.Repeat(">", 20_000)} {
		_, err := RenderToHTML(in, ForFile(100<<10, keep))
		require.ErrorIs(t, err, ErrTooLong, name)
	}
}
