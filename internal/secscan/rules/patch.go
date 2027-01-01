// Package rules finds what a person should look at in the lines of a commit.
package rules

import (
	"regexp"
	"strconv"
	"strings"
)

// Line is an added line and its number in the new file.
type Line struct {
	No   int
	Text string
}

// Lines returns all lines of a file.
func Lines(text string) []Line {
	var out []Line
	for l := range strings.SplitSeq(text, "\n") {
		out = append(out, Line{No: len(out) + 1, Text: strings.TrimSuffix(l, "\r")})
	}
	return out
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// Added returns the added lines of a unified diff of one file.
func Added(patch string) []Line {
	var out []Line
	no := 0
	for text := range strings.SplitSeq(patch, "\n") {
		if m := hunkRe.FindStringSubmatch(text); m != nil {
			no, _ = strconv.Atoi(m[1]) //nolint:errcheck // digits; one too long for an int gives a wrong line number, not a lost line
			continue
		}
		switch {
		case strings.HasPrefix(text, "+"):
			out = append(out, Line{No: no, Text: strings.TrimSuffix(text[1:], "\r")})
			no++
		case strings.HasPrefix(text, " "):
			no++
		}
	}
	return out
}
