package components

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func renderButton(t *testing.T, p ButtonProps, label string) string {
	t.Helper()
	var buf bytes.Buffer
	ctx := templ.WithChildren(context.Background(), templ.Raw(label))
	require.NoError(t, Button(p).Render(ctx, &buf))
	return buf.String()
}

func TestButton_KindsAndSizes(t *testing.T) {
	tests := []struct {
		name string
		p    ButtonProps
		want string
	}{
		{"default", ButtonProps{}, `class="t-btn"`},
		{"primary", ButtonProps{Kind: KindPrimary}, `class="t-btn t-btn-pri"`},
		{"ok small", ButtonProps{Kind: KindOK, Size: SizeSM}, `class="t-btn t-btn-ok t-btn-sm"`},
		{"danger large", ButtonProps{Kind: KindDanger, Size: SizeLG}, `class="t-btn t-btn-bad t-btn-lg"`},
		{"fill with layout class", ButtonProps{Kind: KindFill, Class: "ml-auto"}, `class="t-btn t-btn-fill ml-auto"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, renderButton(t, tt.p, "go"), tt.want)
		})
	}
}

func TestButton_TypeDefaultsToButton(t *testing.T) {
	assert.Contains(t, renderButton(t, ButtonProps{}, "x"), `type="button"`)
	assert.Contains(t, renderButton(t, ButtonProps{Type: "submit"}, "x"), `type="submit"`)
}

func TestButton_AttrsAreEscaped(t *testing.T) {
	html := renderButton(t, ButtonProps{Attrs: map[string]any{"data-x": `"><script>alert(1)</script>`}}, "x")
	assert.False(t, strings.Contains(html, "<script>"), html)
}
