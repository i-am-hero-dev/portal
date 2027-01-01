package components_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/shared/views/components"
)

func TestThemeToggle_RendersButton(t *testing.T) {
	var buf bytes.Buffer

	err := components.ThemeToggle().Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	assert.Contains(t, html, "data-theme-toggle")
	assert.NotContains(t, html, "onclick")
	assert.Contains(t, html, `aria-label="Toggle theme"`)
}

func TestThemeToggle_HasSunAndMoonIcons(t *testing.T) {
	var buf bytes.Buffer

	err := components.ThemeToggle().Render(context.Background(), &buf)
	require.NoError(t, err)

	html := buf.String()
	// Sun icon shown in dark mode
	assert.Contains(t, html, "dark:block")
	// Moon icon hidden in dark mode
	assert.Contains(t, html, "dark:hidden")
}
