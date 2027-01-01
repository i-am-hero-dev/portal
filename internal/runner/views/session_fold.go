package views

import (
	"strings"
	"unicode/utf8"
)

const (
	// maxAgentText and maxEventText are how much of an event's text the page
	// holds. What the agent says is there to be read; the output of a tool is not.
	maxAgentText = 20000
	maxEventText = 2000

	// A text up to this size is shown whole. A fold that would hide foldSlack
	// lines or fewer costs more than it saves. The page measures with the same
	// numbers: .t-clip in terminal.css and static/js/handlers.js.
	foldLines = 15
	foldChars = 1500
	foldSlack = 3
)

// fold bounds the HTML, even for a log made entirely of large tool results, and
// says which text is long. The text stays one: the page hides the end of a long one
// by its height, and only the page knows whether there is an end to hide. The
// answer of the run is not folded.
func (l *sessionLine) fold() {
	l.Label, _ = clipSessionText(l.Label, 64)
	l.Tool, _ = clipSessionText(l.Tool, 80)
	text := strings.ReplaceAll(l.Text, "\r\n", "\n")
	text = strings.TrimRight(strings.ReplaceAll(text, "\r", "\n"), "\n")
	limit, note := maxEventText, "(shortened to 2,000 characters)"
	if l.Markdown {
		limit, note = maxAgentText, "(shortened to 20,000 characters)"
	}
	text, cut := clipSessionText(text, limit)
	if cut {
		l.Cut = note
	}
	l.Text = text
	l.Long = !l.Whole && (strings.Count(text, "\n") >= foldLines+foldSlack || utf8.RuneCountInString(text) > foldChars)
}

func clipSessionText(s string, n int) (string, bool) {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s, false
	}
	return string([]rune(s)[:n]), true
}
