package markdown

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderToHTML_ForQuestion(t *testing.T) {
	for source, want := range map[string]string{
		"":                              "",
		"Use <key> or `<b>`?":           "<p>Use &lt;key&gt; or <code>&lt;b&gt;</code>?</p>\n",
		"<script>alert(1)</script>":     "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>\n",
		"<!-- a\nb -->":                 "<p>&lt;!-- a\nb --&gt;</p>\n",
		"Choose:\n\n[1]: yes":           "<p>Choose:</p>\n<p>[1]: yes</p>\n",
		"<div>\n**b**\n</div>":          "<p>&lt;div&gt;\n<strong>b</strong>\n&lt;/div&gt;</p>\n",
		"a <img src=x onerror=f()> b":   "<p>a &lt;img src=x onerror=f()&gt; b</p>\n",
		"see DEMO-1 and [x](/sessions)": `<p>see <a href="/t/DEMO-1" class="t-key-link" target="_blank" rel="noopener noreferrer">DEMO-1</a> and <a href="/sessions" target="_blank" rel="noopener noreferrer">x</a></p>` + "\n",
	} {
		out, err := RenderToHTML(source, ForQuestion)
		require.NoError(t, err)
		assert.Equal(t, want, string(out), source)
	}
	out, err := RenderToHTML("Use <key>?")
	require.NoError(t, err)
	assert.NotContains(t, string(out), "key", "the other renderer still leaves tags out")
}

func TestPlainText(t *testing.T) {
	for source, want := range map[string]string{
		"":     "",
		"Gap?": "Gap?",
		"**Which** [page](https://example.com/a) for DEMO-1, `a*b`?": "Which page for DEMO-1, a*b?",
		"Pick:\n\n- one\n- two\n\nor\nnone":                          "Pick: one two or none",
		"See https://example.com/a_b_c now":                          "See https://example.com/a_b_c now",
		"a \\* b &amp; <key>":                                        "a * b & <key>",
		"Choose:\n\n[1]: yes":                                        "Choose: [1]: yes",
		"# Title\n\n```\nx := 1\n```\n\n<div>\nt\n</div>":            "Title x := 1 <div> t </div>",
	} {
		assert.Equal(t, want, PlainText(source), source)
	}
}
