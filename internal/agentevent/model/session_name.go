package model

import (
	"strings"
	"unicode"
)

// CleanSessionName folds whitespace and drops control and bidi-format
// characters, so an agent-written name cannot reorder the text around it
// on the page (escaping alone does not stop that).
func CleanSessionName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// MaxSessionTitle caps a session name or title (characters).
const MaxSessionTitle = 200

// DisplayName is what the pages show for the session: the owner's title,
// else Claude Code's name, else "" (the page then shows the short id).
func (s *Session) DisplayName() string {
	if s.Title != "" {
		return s.Title
	}
	return s.Name
}
