package github

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHoldsAgentText(t *testing.T) {
	const skill = ".claude/skills/a/SKILL.md"
	for name, c := range map[string]struct {
		files []ComparedFile
		want  bool
	}{
		"nothing":                       {},
		"code":                          {files: []ComparedFile{{Filename: "main.go"}}},
		"an agent text":                 {files: []ComparedFile{{Filename: skill}}, want: true},
		"an agent text moved away":      {files: []ComparedFile{{Filename: "docs/a.md", Previous: skill}}, want: true},
		"one file short of the cap":     {files: make([]ComparedFile, MaxCommitFiles-1)},
		"as many files as GitHub lists": {files: make([]ComparedFile, MaxCommitFiles), want: true},
	} {
		assert.Equal(t, c.want, holdsAgentText(c.files), name)
	}
}
