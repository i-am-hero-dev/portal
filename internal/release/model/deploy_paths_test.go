package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotInDeploy(t *testing.T) {
	list := []DeployPath{{"runner", "internal/cli/"}, {"ci", "scripts/ci.sh"}}
	for files, want := range map[string]string{
		"internal/cli/a.go": "runner", "internal/cli/sub/a.go": "runner", "scripts/ci.sh": "ci", "scripts/ci.sh internal/cli/a.go internal/cli/b.go": "ci, runner", "internal/cli/a.go docs/a.md": "runner",
		"internal/cli/a.go internal/shop/a.go": "", "internal/client/a.go": "", "internal/cli": "", "internal/cli.go": "",
		"Internal/cli/a.go": "", "x/internal/cli/a.go": "", "scripts/ci.sh.go": "", "scripts/ci.sh/a": "", "scripts/ci": "",
		"docs/a.md": "", "internal/cli/README.md": "", "go.mod internal/cli/a.go": "", "": "",
	} {
		assert.Equal(t, want, NotInDeploy(strings.Fields(files), list), files)
	}
	assert.Empty(t, NotInDeploy([]string{"internal/cli/a.go"}, nil))
}

func TestParseDeployPaths(t *testing.T) {
	got, err := ParseDeployPaths([]byte("not_in_deploy:\n  runner:\n    - internal/cli/ # a note\n  ci: [.github/workflows/ci.yml]\n"))
	require.NoError(t, err)
	assert.Equal(t, []DeployPath{{"ci", ".github/workflows/ci.yml"}, {"runner", "internal/cli/"}}, got)

	for _, bad := range []string{"", "/", ".", "./", "..", "../a", "/a", "./a", "a//b", "a/../b", "a//", "a/*", "a?", "a[b]", `a\b`, "a "} {
		_, err = ParseDeployPaths([]byte("not_in_deploy:\n  runner:\n    - '" + bad + "'\n"))
		assert.Error(t, err, bad)
	}
	for _, bad := range []string{"", "other: []", "not_in_deploy: [a]", "not_in_deploy: {ci: [a], ci: [b]}", "not_in_deploy: {ci: [a]}\nmore: 1", "not_in_deploy: {CI: [a]}", "not_in_deploy: {'': [a]}", "- a", "#" + strings.Repeat("a", maxDeployPathsBytes), "not_in_deploy: {ci: [" + strings.Repeat("a,", maxDeployPaths+1) + "]}"} {
		_, err = ParseDeployPaths([]byte(bad))
		assert.Error(t, err, bad[:min(30, len(bad))])
	}
}

func TestDeployPathsID(t *testing.T) {
	assert.Empty(t, DeployPathsID(nil))
	a, b := DeployPath{"ci", "a"}, DeployPath{"ci", "b"}
	assert.Equal(t, DeployPathsID([]DeployPath{a, b}), DeployPathsID([]DeployPath{b, a}))
	assert.NotEqual(t, DeployPathsID([]DeployPath{a, b}), DeployPathsID([]DeployPath{a}))
	assert.NotEqual(t, DeployPathsID([]DeployPath{a}), DeployPathsID([]DeployPath{{"runner", "a"}}))
}
