package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTextOnly(t *testing.T) {
	for file, want := range map[string]bool{
		".claude/skills/demo/SKILL.md": true, ".claude/settings.json": true, "docs/mockups/a.html": true, "docs/a.md": true,
		"README.md": true, "Notes.MD": true, "CLAUDE.md": true, "internal/shop/CLAUDE.md": true, "web/AGENTS.md": true,
		"oss/notes/v0.2.2.md": true, "oss/public/CODE_OF_CONDUCT.md": true, "oss/public/.github/pull_request_template.md": true,
		".github/ISSUE_TEMPLATE/bug.md": true, "pkg/shop/README.md": true, "web/Changelog.md": true,
		"oss/paths.txt": false, "oss/public/run.sh": false, ".github/workflows/ci.yml": false, ".demo/questions.md": false,
		"internal/oss/a.md": false, "internal/shop/rules.md": false, "plugin/skills/demo/SKILL.md": false,
		"internal/shop/guide.md": false, "main.go": false, "Makefile": false, "internal/docs/a.txt": false,
		"docs.go": false, ".claudex/a": false, "docs": false, "README.md/a.go": false, "": false,
	} {
		assert.Equal(t, want, TextOnly([]string{file}), file)
		assert.False(t, TextOnly([]string{"docs/a.md", file, "main.go"}), file)
	}
	assert.True(t, TextOnly([]string{"docs/a.md", "README.md"}))
	assert.False(t, TextOnly(nil), "an empty change tells nothing")
}
