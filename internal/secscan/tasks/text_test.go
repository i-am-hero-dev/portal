package tasks

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFile_AFileNameAddsNoText(t *testing.T) {
	f := found("exec", "a`\n[x](https://example.com)`.go")
	assert.Contains(t, Text(&f), "- file: `a??[x](https://example.com)?.go`, line 12", "the name stays inside its span")
	assert.Equal(t, 6, strings.Count(Text(&f), "`"), "only the three spans of the text")
	assert.NotContains(t, Title(&f), "`")
	turned := found("exec", "a\u202eog.b")
	assert.Contains(t, Text(&turned), "`a?og.b`", "nothing turns the text around")
}

// What a model found has its kind in words and its sentence, which stays inside its span.
func TestFile_AFindingOfAModel(t *testing.T) {
	f := found("model-injection", "cmd/run.go")
	f.Model, f.Note = "claude-example", "a name from outside `starts` a program\n[x](https://example.com)"
	assert.Contains(t, Title(&f), "text from outside becomes a command")
	assert.Contains(t, Text(&f), "A model (claude-example) read the commit and says: `a name from outside ?starts? a program?[x](https://example.com)`\n")
	assert.NotContains(t, Title(&f)+Text(&f), "model-injection")
	rule := found("exec", "cmd/run.go")
	assert.NotContains(t, Text(&rule), "read the commit", "a rule has no sentence")
}
