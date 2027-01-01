package markdown

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRender_MarkHighlight(t *testing.T) {
	tests := []struct{ name, in, want, not string }{
		{"simple", "a ==key phrase== b", "<p>a <mark>key phrase</mark> b</p>", ""},
		{"nested emphasis", "==**bold** mark==", "<mark><strong>bold</strong> mark</mark>", ""},
		{"comparison stays text", "if a == b then", "if a == b then", "<mark>"},
		{"three equals stay text", "===x===", "===x===", "<mark>"},
		{"code is untouched", "`==x==`", "<code>==x==</code>", "<mark>"},
		{"payload is escaped", "==<img src=x onerror=alert(1)>==", "<mark>", "<img"},
		{"script is escaped", "==<script>alert(1)</script>==", "<mark>", "<script"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := RenderToHTML(tt.in)
			require.NoError(t, err)
			assert.Contains(t, string(got), tt.want)
			if tt.not != "" {
				assert.NotContains(t, string(got), tt.not)
			}
		})
	}
}
