package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A long position is cut between words, so that no link leads elsewhere.
func TestNewPosition_CutsBetweenWords(t *testing.T) {
	words := strings.Repeat("ж", maxPositionChars-10)
	p := NewPosition(&Comment{Body: words + " https://example.com/docs/long"}, " Codex ")
	assert.Equal(t, Position{CommentID: p.CommentID, Model: "Codex", Text: words + " …", Cut: true}, p)

	whole := strings.Repeat("a", maxPositionChars)
	p = NewPosition(&Comment{Body: whole}, "Codex")
	assert.Equal(t, whole, p.Text)
	assert.False(t, p.Cut)
	assert.Equal(t, whole+"…", NewPosition(&Comment{Body: whole + "a"}, "Codex").Text)
}
