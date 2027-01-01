package modelread

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// tickRe is a backslash that backticks take away, tickWordRe one in the word of a text.
	tickRe = regexp.MustCompile("\\\\([\\\\$`\"])")
	// subRe starts a command in a command.
	subRe      = regexp.MustCompile(`[$<>]\(`)
	tickWordRe = regexp.MustCompile("<<[^;|&<>]*\\\\[\\\\$`\"]")
)

// maxStarts is how many starts of the word are followed over joined lines.
const maxStarts = 8

var looseSigns = strings.NewReplacer(`\`, "", "\t", "")

// ends says whether the line ends the text, and what stands behind the word. It takes the line
// in. When the shells do not agree on it, or it hangs on a backtick, the text has no end here.
func (d *heredoc) ends(line string, l lang) (after string, over bool) {
	if d.endless {
		return "", false
	}
	joined, maybe := d.joined, d.maybe
	var before []string
	if joined || maybe {
		before = d.before
	}
	if !joined || maybe { // the line may also stand for itself
		before = append(before, "")
	}
	bare := strings.TrimRight(line, `\`)
	signs := len(line) - len(bare)
	if l.cr {
		signs = 0
	}
	d.joined, d.maybe = !d.quoted && signs%2 == 1, d.tick && signs > 0 || d.sub && signs%2 == 1
	word, makes := loose(d.word), false
	d.before = nil
	for _, start := range before {
		makes = makes || loose(start+line+l.end()) == word
		if start = loose(start + bare); (d.joined || d.maybe) && strings.HasPrefix(word, start) && !slices.Contains(d.before, start) {
			d.before = append(d.before, start)
		}
	}
	// A backtick may end the command, and with it a text that had no end yet. Lines that could
	// begin the word in too many ways are not followed: the work would grow with their number.
	d.endless = d.endless || d.tick && strings.Contains(line, "`") || len(d.before) > maxStarts
	if d.endless {
		return "", false
	}
	if d.op == "<<<" {
		after, over = strings.CutPrefix(strings.TrimSpace(line), strings.TrimSuffix(d.word, "\r"))
		return after, !joined && over && docEndRe.MatchString(after)
	}
	over = d.is(line, l)
	switch {
	case (joined || maybe) && makes, d.tick && makes && (tickRe.MatchString(line) || strings.Contains(d.word, `\`) || !over && strings.Contains(line, `\`)):
		d.endless = true
		return "", false
	}
	return "", over && !joined
}

// loose is a text without its backslashes and tabs and the space before it. A line that is joined or
// in backticks can lose any of them, once for each command around it, so only the rest is compared.
func loose(text string) string {
	return strings.TrimLeft(looseSigns.Replace(text), " ")
}

// is says whether the line is the word.
func (d *heredoc) is(line string, l lang) bool {
	switch {
	case d.own && d.op != "<<":
		line = strings.TrimLeft(line, " \t")
	case d.op == "<<-":
		line = strings.TrimLeft(line, "\t")
	}
	return line+l.end() == d.word
}
