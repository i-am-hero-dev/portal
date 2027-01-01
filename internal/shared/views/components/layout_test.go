package components_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/shared/views/components"
)

func TestLayout_RendersBasicStructure(t *testing.T) {
	var buf bytes.Buffer
	props := components.LayoutProps{Title: "Test Page"}

	err := components.Layout(props).Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	assert.Contains(t, html, "<!doctype html>")
	assert.Contains(t, html, `<title>Test Page - iamhero.dev</title>`)
	assert.Contains(t, html, `href="/static/css/app.css?v=`)
	assert.Contains(t, html, `htmx.min.js`)
	assert.Contains(t, html, `fonts.googleapis.com`)
	assert.Contains(t, html, `JetBrains+Mono`)
	assert.Contains(t, html, `bg-background`)
	assert.Contains(t, html, `text-foreground`)
	assert.Contains(t, html, `font-sans`)
}

func TestLayout_RendersMetaDescription(t *testing.T) {
	var buf bytes.Buffer
	props := components.LayoutProps{
		Title:       "SEO Page",
		Description: "A great page",
	}

	err := components.Layout(props).Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	assert.Contains(t, html, `name="description"`)
	assert.Contains(t, html, `A great page`)
	assert.Contains(t, html, `og:description`)
}

func TestLayout_OmitsMetaWhenEmpty(t *testing.T) {
	var buf bytes.Buffer
	props := components.LayoutProps{Title: "Minimal"}

	err := components.Layout(props).Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	assert.NotContains(t, html, `name="description"`)
	assert.NotContains(t, html, `og:image`)
}

func TestLayout_AppendsBodyClass(t *testing.T) {
	var buf bytes.Buffer
	props := components.LayoutProps{
		Title:     "Login",
		BodyClass: "flex items-center",
	}

	err := components.Layout(props).Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	assert.True(t, strings.Contains(html, "flex items-center"))
}

func TestLayout_ThemeScript(t *testing.T) {
	var buf bytes.Buffer
	props := components.LayoutProps{Title: "Theme"}

	err := components.Layout(props).Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	// The theme code is an external file: the CSP forbids inline scripts.
	assert.Contains(t, html, `/static/js/theme.js`)
	assert.NotContains(t, html, `localStorage.getItem`)
	assert.Contains(t, html, `{"allowEval":false,"defaultSettleDelay":0}`)
}
