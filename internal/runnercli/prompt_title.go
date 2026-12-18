package runnercli

import (
	"encoding/json"
	"strings"
	"unicode"
)

// maxPromptTitleRunes bounds the task title in the agent prompt: a title is a
// one-line label, and a long one is more room for smuggled instructions.
const maxPromptTitleRunes = 200

// quoteTitle renders a task title for the agent prompt as a JSON string.
// Titles come from agents, webhooks and outside issues (untrusted), so the
// title is shown as quoted data (HERO-263): control characters (newlines,
// escapes, bidi marks) are dropped so it cannot start a new line of
// instructions, runs of spaces collapse, and the length is capped.
func quoteTitle(title string) string {
	var b strings.Builder
	for _, r := range title {
		switch {
		case unicode.IsSpace(r):
			_, _ = b.WriteString(" ")
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			// dropped: C0/C1 controls and format characters (bidi, zero width)
		default:
			_, _ = b.WriteRune(r)
		}
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	if rs := []rune(clean); len(rs) > maxPromptTitleRunes {
		clean = string(rs[:maxPromptTitleRunes]) + "..."
	}
	out, err := json.Marshal(clean)
	if err != nil { // a string always marshals; fail closed anyway
		return `""`
	}
	return string(out)
}
