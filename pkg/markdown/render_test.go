package markdown

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderToHTML_PlainText(t *testing.T) {
	html, err := RenderToHTML("Hello world")
	require.NoError(t, err)
	assert.Contains(t, string(html), "Hello world")
	assert.Contains(t, string(html), "<p>")
}

func TestRenderToHTML_CodeBlock_GoHighlighting(t *testing.T) {
	source := "```go\nfmt.Println(\"hello\")\n```"
	html, err := RenderToHTML(source)
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "chroma")
	assert.Contains(t, result, "<code")
}

func TestRenderToHTML_CodeBlock_MultipleLanguages(t *testing.T) {
	source := "```js\nconsole.log('hi')\n```\n\n```python\nprint('hi')\n```"
	html, err := RenderToHTML(source)
	require.NoError(t, err)
	result := string(html)
	assert.Equal(t, 2, strings.Count(result, "chroma"))
}

func TestRenderToHTML_InlineCode(t *testing.T) {
	html, err := RenderToHTML("Use `fmt.Println` here")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "<code>fmt.Println</code>")
}

func TestRenderToHTML_BoldAndItalic(t *testing.T) {
	html, err := RenderToHTML("**bold** and *italic*")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "<strong>bold</strong>")
	assert.Contains(t, result, "<em>italic</em>")
}

func TestRenderToHTML_UnorderedList(t *testing.T) {
	html, err := RenderToHTML("- item one\n- item two")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "<ul>")
	assert.Contains(t, result, "<li>item one</li>")
	assert.Contains(t, result, "<li>item two</li>")
}

func TestRenderToHTML_OrderedList(t *testing.T) {
	html, err := RenderToHTML("1. first\n2. second")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "<ol>")
	assert.Contains(t, result, "<li>first</li>")
	assert.Contains(t, result, "<li>second</li>")
}

func TestRenderToHTML_NestedList(t *testing.T) {
	html, err := RenderToHTML("- parent\n  - child")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "<ul>")
	assert.Contains(t, result, "parent")
	assert.Contains(t, result, "child")
	// Nested list: two <ul> tags.
	assert.Equal(t, 2, strings.Count(result, "<ul>"))
}

func TestRenderToHTML_Headings(t *testing.T) {
	tests := []struct {
		md  string
		tag string
	}{
		{"# H1", "<h1>"},
		{"## H2", "<h2>"},
		{"### H3", "<h3>"},
		{"#### H4", "<h4>"},
		{"##### H5", "<h5>"},
		{"###### H6", "<h6>"},
	}
	for _, tt := range tests {
		html, err := RenderToHTML(tt.md)
		require.NoError(t, err)
		assert.Contains(t, string(html), tt.tag, "expected %s for input %q", tt.tag, tt.md)
	}
}

func TestRenderToHTML_GFMTable(t *testing.T) {
	source := "| A | B |\n|---|---|\n| 1 | 2 |"
	html, err := RenderToHTML(source)
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, "<table>")
	assert.Contains(t, result, "<th>A</th>")
	assert.Contains(t, result, "<td>1</td>")
}

func TestRenderToHTML_Link_TargetBlank(t *testing.T) {
	html, err := RenderToHTML("[example](https://example.com)")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, `target="_blank"`)
	assert.Contains(t, result, `rel="noopener noreferrer"`)
	assert.Contains(t, result, `href="https://example.com"`)
}

func TestRenderToHTML_XSS_ScriptTag(t *testing.T) {
	html, err := RenderToHTML(`<script>alert('xss')</script>`)
	require.NoError(t, err)
	result := string(html)
	assert.NotContains(t, result, "<script>")
	assert.NotContains(t, result, "</script>")
}

func TestRenderToHTML_XSS_ImgOnerror(t *testing.T) {
	html, err := RenderToHTML(`<img onerror="alert(1)">`)
	require.NoError(t, err)
	result := string(html)
	assert.NotContains(t, result, "onerror")
	assert.NotContains(t, result, "alert")
}

func TestRenderToHTML_EmptyInput(t *testing.T) {
	html, err := RenderToHTML("")
	require.NoError(t, err)
	assert.Equal(t, "", string(html))
}

func TestRenderToHTML_WhitespaceOnly(t *testing.T) {
	html, err := RenderToHTML("   \n\t\n  ")
	require.NoError(t, err)
	assert.Equal(t, "", string(html))
}

func TestRenderToHTML_TaskList(t *testing.T) {
	source := "- [x] done\n- [ ] pending"
	html, err := RenderToHTML(source)
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, `type="checkbox"`)
	assert.Contains(t, result, "done")
	assert.Contains(t, result, "pending")
}

func TestRenderToHTML_FilePathInsideCodeBlock(t *testing.T) {
	source := "```go\n// internal/task/model/comment.go\npackage model\n```"
	html, err := RenderToHTML(source)
	require.NoError(t, err)
	result := string(html)
	assert.NotContains(t, result, `href="/kg/files/internal/task/model/comment.go"`)
	assert.Contains(t, result, "internal/task/model/comment.go")
}

func TestRenderToHTML_GFMAutolink(t *testing.T) {
	html, err := RenderToHTML("Visit https://example.com for details")
	require.NoError(t, err)
	result := string(html)
	assert.Contains(t, result, `href="https://example.com"`)
	assert.Contains(t, result, `target="_blank"`)
	assert.Contains(t, result, `rel="noopener noreferrer"`)
}

func TestRenderToHTML_LinkTitleEscaped(t *testing.T) {
	// Verify link titles with quotes are HTML-escaped to prevent attribute injection.
	// Without escaping: title="x" onclick="alert(1)" — XSS via attribute injection.
	// With escaping: title="x&quot; onclick=&quot;alert(1)" — onclick is harmless text.
	html, err := RenderToHTML(`[click](https://example.com 'x" onclick="alert(1)')`)
	require.NoError(t, err)
	result := string(html)
	// The " chars must be escaped as &quot; so the title attribute boundary is preserved.
	assert.Contains(t, result, `&quot;`, "double quotes in title must be HTML-escaped")
	// Verify onclick is NOT a standalone attribute (would appear as: " onclick=").
	// It should be inside the title value: title="x&quot; onclick=&quot;alert(1)".
	assert.Contains(t, result, `title="x&quot;`, "escaped title must contain the full value")
}

func TestRenderToHTML_Strikethrough(t *testing.T) {
	html, err := RenderToHTML("~~deleted~~")
	require.NoError(t, err)
	assert.Contains(t, string(html), "<del>deleted</del>")
}

func TestRenderToHTML_XSS_JavascriptURL(t *testing.T) {
	html, err := RenderToHTML("[click](javascript:alert(1))")
	require.NoError(t, err)
	result := string(html)
	// IsDangerousURL blocks javascript: scheme — href must be empty.
	assert.NotContains(t, result, "javascript:")
	assert.Contains(t, result, `href=""`)
}

func TestRenderToHTML_XSS_DataURL(t *testing.T) {
	html, err := RenderToHTML(`[click](data:text/html,<script>alert(1)</script>)`)
	require.NoError(t, err)
	result := string(html)
	assert.NotContains(t, result, "data:text/html")
	assert.Contains(t, result, `href=""`)
}

func TestRenderToHTML_XSS_VBScriptURL(t *testing.T) {
	html, err := RenderToHTML("[click](vbscript:MsgBox)")
	require.NoError(t, err)
	result := string(html)
	assert.NotContains(t, result, "vbscript:")
	assert.Contains(t, result, `href=""`)
}

func TestRenderToHTML_FilePathWordBoundary(t *testing.T) {
	// "myinternal/foo.go" should NOT match — "internal" must be at a word boundary.
	html, err := RenderToHTML("See myinternal/foo.go for details")
	require.NoError(t, err)
	result := string(html)
	assert.NotContains(t, result, `href="/kg/files/internal/foo.go"`)
}

// Agent- and user-written text goes through RenderToHTML into templ.Raw,
// so no payload may come out as a live tag or a javascript: link.
func TestRenderToHTML_NoLiveMarkupFromPayloads(t *testing.T) {
	payloads := []string{
		`<img src=x onerror=alert(1)>`,
		`<script>alert(1)</script>`,
		`[x](javascript:alert(1))`,
		`<javascript:alert(1)>`,
		`[x](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)`,
		"see internal/a.go and [t](https://e.com \"internal/b.go\")",
	}
	for _, p := range payloads {
		out, err := RenderToHTML(p)
		require.NoError(t, err, p)
		low := strings.ToLower(string(out))
		assert.NotContains(t, low, "<img", p)
		assert.NotContains(t, low, "<script", p)
		assert.NotContains(t, low, "javascript:", p)
		assert.NotContains(t, low, `href="data:`, p)
	}
}

// A bare URL is a GFM autolink; its text must show (it rendered as an
// empty <a> before).
func TestRenderToHTML_AutolinkHasText(t *testing.T) {
	out, err := RenderToHTML("see https://iamhero.dev/x?a=1&b=2 now")
	require.NoError(t, err)
	assert.Contains(t, string(out), `>https://iamhero.dev/x?a=1&amp;b=2</a>`)
}

func TestRenderToHTML_SameSiteLinksOpenInPlace(t *testing.T) {
	out, err := RenderToHTML("[b](/v/s/b.md) [ext](https://x.test) [proto](//evil.test/x)")
	require.NoError(t, err)
	assert.Contains(t, string(out), `<a href="/v/s/b.md">b</a>`)
	assert.Contains(t, string(out), `<a href="https://x.test" target="_blank"`)
	assert.Contains(t, string(out), `<a href="//evil.test/x" target="_blank"`)
}

// obsidian:// is allowed only as obsidian://open?vault=…&file=…; other
// actions (new, daily, hook-get-address) write into the vault when clicked.
func TestRender_ObsidianOnlyOpen(t *testing.T) {
	ok, err := RenderToHTML("[a](obsidian://open?vault=v&file=f)")
	require.NoError(t, err)
	assert.Contains(t, string(ok), `href="obsidian://open?vault=v&amp;file=f"`)
	for _, md := range []string{
		"[a](obsidian://new?vault=v&file=f&content=x)",
		"[a](obsidian://open?vault=v)",
		"<obsidian://hook-get-address>",
	} {
		out, err := RenderToHTML(md)
		require.NoError(t, err)
		assert.NotContains(t, string(out), `href="obsidian:`, md)
	}
}

// Schemes hidden behind backslash escapes or HTML character references are
// resolved by the browser/goldmark only after a raw-bytes check, so the check
// must run on the resolved destination (HERO-326).
func TestRender_EncodedSchemesRejected(t *testing.T) {
	for _, md := range []string{
		`[x](javascript\:alert(1))`,
		`[x](&#106;avascript:alert(1))`,
		`[x](&#x6A;avascript:alert(1))`,
		`[x](java&#115;cript:alert(1))`,
		`[x](javascript&colon;alert(1))`,
		`[x](obsidian&colon;//new?vault=v&file=f)`,
		`[x](obsidian\://new?vault=v&file=f)`,
		`[x](ftp://example.com/a)`,
		`[x](file:///etc/passwd)`,
		"[x](<java\tscript:alert(1)>)",
	} {
		out, err := RenderToHTML(md)
		require.NoError(t, err)
		low := strings.ToLower(string(out))
		assert.NotContains(t, low, "javascript:", md)
		assert.NotContains(t, low, "obsidian:", md)
		assert.NotContains(t, low, "ftp:", md)
		assert.NotContains(t, low, "file:", md)
		assert.Contains(t, low, `href=""`, md)
	}
}

func TestRender_AllowedLinkSchemes(t *testing.T) {
	for md, want := range map[string]string{
		`[x](https://example.com/a)`:          `href="https://example.com/a"`,
		`[x](mailto:a@example.com)`:           `href="mailto:a@example.com"`,
		`[x](/tasks/HERO-1)`:                  `href="/tasks/HERO-1"`,
		`[x](#frag)`:                          `href="#frag"`,
		`[x](docs/a.md)`:                      `href="docs/a.md"`,
		`[x](obsidian://open?vault=v&file=f)`: `href="obsidian://open?vault=v&amp;file=f"`,
	} {
		out, err := RenderToHTML(md)
		require.NoError(t, err)
		assert.Contains(t, string(out), want, md)
	}
}
