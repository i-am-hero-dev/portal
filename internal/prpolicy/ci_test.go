package prpolicy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCI(t *testing.T) {
	c, err := ParseCI([]byte("# when\nlabel: ci\ncheck: build\n"))
	require.NoError(t, err)
	assert.Equal(t, CI{Label: "ci", Check: "build"}, c)
	assert.True(t, c.ByLabel())
	assert.False(t, CI{}.ByLabel())

	_, err = ParseCI([]byte("label: " + strings.Repeat("ї", maxLabel) + "\ncheck: b\n"))
	require.NoError(t, err, "exactly at the limit")

	for name, tc := range map[string]struct{ body, want string }{
		"empty":            {"", "both needed"},
		"no check":         {"label: ci\n", "both needed"},
		"no label":         {"check: build\n", "both needed"},
		"unknown key":      {"label: ci\ncheck: build\nchecks: x\n", "checks is not a setting"},
		"key twice":        {"label: ci\nlabel: cd\ncheck: build\n", "already defined"},
		"a list":           {"label: [ci]\ncheck: build\n", "label must be a name"},
		"a bool":           {"label: true\ncheck: build\n", "label must be a name"},
		"two labels":       {"label: a,b\ncheck: build\n", "both needed"},
		"a space around":   {"label: ' ci'\ncheck: build\n", "both needed"},
		"a label too long": {"label: " + strings.Repeat("a", maxLabel+1) + "\ncheck: b\n", "both needed"},
		"too large":        {strings.Repeat("#", maxBytes+1), "larger than"},
	} {
		_, err := ParseCI([]byte(tc.body))
		require.ErrorIs(t, err, ErrUnusable, name)
		require.ErrorContains(t, err, tc.want, name)
		assert.Contains(t, err.Error(), CIPath, name)
	}
}
