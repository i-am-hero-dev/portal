package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// textAround is how much of what stayed is kept beside a change inside a sentence.
	textAround = 40
	// textCells limits the table that compares two texts. Above it all that lies
	// between their common start and end counts as changed.
	textCells = 1 << 20
)

// textChange is what one text lost, and what it got, in lines for a reader.
type textChange struct{ gone, came []string }

// changeOf compares two texts by sentences, in their order: a sentence that moved, say
// under "Not in this task", is a change too.
func changeOf(before, after string) textChange {
	gone, came := diff(sentences(before), sentences(after))
	if len(gone) == 1 && len(came) == 1 && gone[0] != came[0] {
		a, b := apart(gone[0], came[0])
		return textChange{gone: []string{"  changed: " + strconv.Quote(a) + " to " + strconv.Quote(b)}}
	}
	var c textChange
	for _, s := range gone {
		if i := slices.Index(came, s); i >= 0 {
			came = slices.Delete(came, i, i+1)
			c.gone = append(c.gone, "  moved: "+strconv.Quote(s))
			continue
		}
		c.gone = append(c.gone, "  removed: "+strconv.Quote(s))
	}
	for _, s := range came {
		c.came = append(c.came, strconv.Quote(s))
	}
	if len(c.gone)+len(c.came) == 0 {
		c.gone = []string{"  no words changed"}
	}
	return c
}

// diff is what a has and b does not, and the other way round, by the longest common
// subsequence.
func diff(a, b []string) (gone, came []string) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if len(a)*len(b) > textCells {
		return slices.Clone(a), slices.Clone(b)
	}
	// same[i][j] is the length for a[i:] and b[j:].
	same := make([][]int32, len(a)+1)
	for i := range same {
		same[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				same[i][j] = same[i+1][j+1] + 1
			} else {
				same[i][j] = max(same[i+1][j], same[i][j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			i, j = i+1, j+1
		case same[i+1][j] >= same[i][j+1]:
			gone = append(gone, a[i])
			i++
		default:
			came = append(came, b[j])
			j++
		}
	}
	return append(gone, a[i:]...), append(came, b[j:]...)
}

var (
	// ownLine is a line that belongs to no paragraph: a heading, a table row, a tag.
	ownLine = regexp.MustCompile("^(#|\\||@|```)")
	// newItem starts a list item, a quote or a step of a scenario.
	newItem = regexp.MustCompile(`^([-*+>] |\d+[.)] |(Scenario:|Given|When|Then|And|But)( |$))`)
)

// sentences splits a markdown text. A paragraph that is only wrapped otherwise gives
// the same sentences.
func sentences(text string) []string {
	var blocks []string
	open := false // the next line goes on with the last block
	for line := range strings.Lines(text) {
		line = oneLine(line)
		switch {
		case line == "":
			open = false
		case ownLine.MatchString(line):
			blocks, open = append(blocks, line), false
		case open && !newItem.MatchString(line):
			blocks[len(blocks)-1] += " " + line
		default:
			blocks, open = append(blocks, line), true
		}
	}
	var out []string
	for _, b := range blocks {
		for _, s := range strings.SplitAfter(b, ". ") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// apart cuts what two versions of one sentence share at both ends, so that the
// quote shows the words that differ.
func apart(a, b string) (ofA, ofB string) {
	x, y := []rune(a), []rune(b)
	start, end := 0, 0
	for start < min(len(x), len(y)) && x[start] == y[start] {
		start++
	}
	for end < min(len(x), len(y))-start && x[len(x)-1-end] == y[len(y)-1-end] {
		end++
	}
	start, end = max(0, start-textAround), max(0, end-textAround)
	cut := func(r []rune) string {
		s := string(r[start : len(r)-end])
		if start > 0 {
			s = "…" + s
		}
		if end > 0 {
			s += "…"
		}
		return s
	}
	return cut(x), cut(y)
}
