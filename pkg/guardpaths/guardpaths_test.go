package guardpaths

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSensitive(t *testing.T) {
	for p, want := range map[string]bool{
		".github/workflows/ci.yml": true,
		".github":                  true,
		"./.github/workflows/x":    true,
		".github//workflows/x":     true,
		".GitHub/workflows/x":      true,
		".iamhero/recipe.yml":      true,
		".claude/settings.json":    true,
		"CODEOWNERS":               true,
		"docs/CODEOWNERS":          true,
		`".github/a b.yml"`:        true,
		"x/../.github/a":           true,
		"main.go":                  false,
		"docs/github.md":           false,
		"src/.github/x":            false, // only the repo root's .github is special
		"iamhero/recipe.yml":       false,
		"codeowners.md":            false,
	} {
		assert.Equal(t, want, Sensitive(p), p)
	}
	assert.Equal(t, []string{".claude/a"}, Filter([]string{"a.go", ".claude/a"}))
}
