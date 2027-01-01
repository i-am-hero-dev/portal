package guardpaths

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The whole table: what the runner pushes, and what iamhero merges.
func TestAgentText(t *testing.T) {
	for p, want := range map[string]bool{
		".claude/skills/a/SKILL.md": true, "./.Claude/Agents/a.md": true, ".claude/commands/b.md": true,
		".claude/skills": false, ".claude/settings.json": false, "docs/.claude/skills/a.md": false, "a.go": false,
	} {
		assert.Equal(t, want, AgentText(p), p)
	}
}

func TestPaths(t *testing.T) {
	own := []string{"infra/", "Makefile.local", "scripts/deploy*", "scripts/ci-*"}
	type want struct{ noPush, owner bool }
	free, merge, push := want{}, want{owner: true}, want{noPush: true, owner: true}
	for p, w := range map[string]want{
		".github/workflows/ci.yml":     push,
		".github":                      push,
		"./.github/workflows/x":        push,
		".github//workflows/x":         push,
		".GitHub/workflows/x":          push,
		`".github/a b.yml"`:            push,
		"x/../.github/a":               push,
		".iamhero/recipe.yml":          push,
		".iamhero/pull-requests.yaml":  push,
		"CODEOWNERS":                   push,
		"docs/CODEOWNERS":              push,
		".claude/settings.json":        push,
		".claude/settings.local.json":  push,
		".claude/hooks/x.sh":           push,
		".claude/new-thing/x":          push,
		".claude/skills":               push, // a link in the place of the folder
		".claude/skills/../hooks/x":    push,
		".claude/skills/CODEOWNERS":    push,
		".claude/skills-old/x":         push,
		".claude/skills/a/SKILL.md":    free,
		".claude/commands/a.md":        free,
		".claude/agents/a.md":          free,
		".Claude/Agents/a.md":          free,
		".githooks/pre-push":           merge,
		".husky/pre-commit":            merge,
		".codex/config.toml":           merge,
		".Codex":                       merge,
		".cursor/rules/a.mdc":          merge,
		".gemini/settings.json":        merge,
		".mcp.json":                    merge,
		"tools/.mcp.json":              merge,
		"mcp.json":                     free,
		".codexrc":                     free,
		".githooks":                    merge,
		".git-dod.conf":                merge,
		"infra/hosts/a.yml":            merge,
		"infra":                        merge,
		"Infra/a":                      merge,
		"makefile.local":               merge,
		"scripts/deploy.sh":            merge,
		"scripts/deploy_check_test.go": merge,
		"scripts/deploy-tools/a/b.sh":  merge,
		"scripts/ci-runner/x":          merge,
		"scripts/old/deploy.sh":        free,
		"scripts":                      free,
		"src/infra/x":                  free,
		"Makefile":                     free,
		"main.go":                      free,
		"docs/github.md":               free,
		"src/.github/x":                free, // only the root's .github is special
		"iamhero/recipe.yml":           free,
		"codeowners.md":                free,
	} {
		assert.Equal(t, w, want{NoPush(p), OwnerMerges(p, own)}, p)
		assert.Equal(t, map[want]Class{free: Free, merge: Held, push: Blocked}[w], Classify(p, own), p)
	}
	assert.False(t, OwnerMerges("infra/a", nil), "without a list of the project only the shared one counts")
	assert.Equal(t, []string{".claude/a", "infra/b"}, FilterOwner([]string{"a.go", ".claude/a", "infra/b"}, own))
}

func TestCheckPattern(t *testing.T) {
	for _, ok := range []string{"infra/", "Makefile.local", "scripts/deploy*", "a/b/c/", ".config", "scripts/ci-[a-z]*"} {
		assert.NoError(t, CheckPattern(ok), ok)
	}
	for _, bad := range []string{"", " a", "/infra", "!infra/", "infra/**", "a//b", "./a", "a/../b", "..", "../x", ".", "/", "a[", "a//"} {
		assert.Error(t, CheckPattern(bad), bad)
	}
	assert.True(t, OwnerMerges("anything", []string{"a["}), "a broken entry holds, it frees nothing")
}

// What limits agents is told from the other held paths, whatever the case or the folder.
func TestLimitsAgents(t *testing.T) {
	for p, want := range map[string]bool{
		".iamhero/pull-requests.yaml": true, "./.iamhero//run.yaml": true, ".iamhero": true,
		".claude/settings.json": true, ".Claude/new/x": true, ".claude/skills": true,
		".claude/skills/a/SKILL.md": false, ".claude/agents/a.md": false, ".claude/skills/../settings.json": true,
		"CODEOWNERS": true, ".github/CODEOWNERS": true, "codeowners.md": false,
		".githooks/pre-push": true, ".git-dod.conf": true, "plugin/hooks/stop.sh": true, "scripts/install-git-hooks.sh": true,
		".husky/pre-commit": true, ".github/workflows/verify-commits.yml": true, "infra/files/agent-egress.sh": true, ".codex/config.toml": true, ".cursor/rules": true, "tools/.mcp.json": true,
		".github/workflows/ci.yml": false, "infra/hosts.yml": false, "scripts/deploy.sh": false, "scripts/ci-runner/x": false,
	} {
		assert.Equal(t, want, LimitsAgents(p), p)
	}
	for _, p := range slices.Concat(limitDirs, limitFiles, ownerDirs, ownerFiles) {
		assert.True(t, OwnerMerges(p, nil), "held without a list of the project: "+p)
		assert.True(t, LimitsAgents(p), p)
	}
}
