package proto

import (
	"strings"
	"unicode"
)

// MaxTierNote bounds Run.TierNote in the prompt: the runner cuts the rest.
const MaxTierNote = 1800

// CutTierNote is the tier note as the prompt carries it: one line of at most MaxTierNote
// bytes. The hub builds the note to survive this cut.
func CutTierNote(note string) string {
	// Only line breaks go: a command in the note keeps its spaces.
	note = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || c == '\u2028' || c == '\u2029' {
			return ' '
		}
		return c
	}, note))
	if len(note) > MaxTierNote {
		note = note[:MaxTierNote]
	}
	return note
}
