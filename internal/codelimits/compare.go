package codelimits

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// OneLine escapes what could start another line or hide one, so that no name of a file
// and no output of a tool can forge a finding.
func OneLine(finding string) string {
	var b strings.Builder
	for len(finding) > 0 {
		r, size := utf8.DecodeRuneInString(finding)
		first := finding[0]
		finding = finding[size:]
		// A byte that is no UTF-8 is written as itself: two names that differ in one stay two.
		if r == utf8.RuneError && size == 1 {
			fmt.Fprintf(&b, `\x%02x`, first)
			continue
		}
		if r != '\\' && unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		quoted := strconv.QuoteRune(r)
		b.WriteString(quoted[1 : len(quoted)-1])
	}
	return b.String()
}

// lineCounts are the numbers in the findings that change when lines move. Each pattern is
// a whole message, so the digits of a path or of a rule stay.
var lineCounts = []struct {
	of   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`^(.*):\d+: comment has \d+ lines, (longest \d+ characters; limit .*)$`), "$1: comment has lines, $2"},
	{regexp.MustCompile(`^(.*):\d+: (the comment names the task .*)$`), "$1: $2"},
	{regexp.MustCompile(`^(.*) has \d+ lines, the limit is \d+(: split it by responsibility)$`), "$1 has lines, the limit is$2"},
	{regexp.MustCompile(`^(.*long_files\.txt: .*) \d+(: this list only shrinks, .*)$`), "$1$2"},
}

// Added returns the findings of the merged tree that the base does not have, one for one:
// a second copy of a known finding is new.
func Added(merged, base []string) []string {
	same := func(finding string) string {
		for _, c := range lineCounts {
			finding = c.of.ReplaceAllString(finding, c.with)
		}
		return finding
	}
	exact, known := map[string]int{}, map[string]int{}
	for _, f := range base {
		exact[f]++
		known[same(f)]++
	}
	// A finding that did not move takes its own of the base first, so the new one is named.
	stayed := make([]bool, len(merged))
	for i, f := range merged {
		if exact[f] > 0 {
			exact[f]--
			known[same(f)]--
			stayed[i] = true
		}
	}
	var out []string
	for i, f := range merged {
		if k := same(f); !stayed[i] && known[k] > 0 {
			known[k]--
		} else if !stayed[i] {
			out = append(out, f)
		}
	}
	return out
}
