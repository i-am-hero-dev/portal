package markdown

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderToHTML_ForLog(t *testing.T) {
	out, err := RenderToHTML("# Done\n\n- **Built:** <run> of DEMO-7\n\n###### small\n\n<script>alert(1)</script>\n\none\ntwo ![label](https://example.com/x.png?d=1)", ForLog)
	require.NoError(t, err)
	s := string(out)
	require.Contains(t, s, "<h4>Done</h4>")
	require.Contains(t, s, "<h6>small</h6>")
	require.Contains(t, s, "<strong>Built:</strong> &lt;run&gt; of")
	require.Contains(t, s, "DEMO-7</a>")
	require.Contains(t, s, "&lt;script&gt;")
	require.NotContains(t, s, "<h1")
	require.Contains(t, s, "one<br>\ntwo label", "lines stay apart, a picture is its label")
	require.NotContains(t, s, "example.com")
}
