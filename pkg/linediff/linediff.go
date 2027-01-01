// Package linediff computes a line-by-line diff between two texts, so a
// person can see what changed between two versions of a document (the
// project PRD history). It is a longest-common-subsequence diff over the
// changed middle of the texts; a very large middle falls back to "all
// removed, all added", which is still correct, only less precise.
package linediff

import "strings"

// Op is the kind of a diff line.
type Op string

// Diff line kinds.
const (
	Same    Op = "same"
	Added   Op = "added"
	Removed Op = "removed"
)

// Line is one line of the diff.
type Line struct {
	Op   Op
	Text string
}

// maxCells bounds the LCS table of the changed middle (lines × lines);
// past it the middle becomes a whole replace. 250k int32 cells are 1 MB.
const maxCells = 250_000

// Lines returns the diff that turns a into b. The common head and tail are
// cut off first: an edit of a long document usually touches a few lines, so
// the LCS table stays small however long the text is.
func Lines(a, b string) []Line {
	al, bl := split(a), split(b)
	head := 0
	for head < len(al) && head < len(bl) && al[head] == bl[head] {
		head++
	}
	tail := 0
	for tail < len(al)-head && tail < len(bl)-head && al[len(al)-1-tail] == bl[len(bl)-1-tail] {
		tail++
	}
	out := make([]Line, 0, len(al)+len(bl))
	for _, l := range al[:head] {
		out = append(out, Line{Same, l})
	}
	out = append(out, middle(al[head:len(al)-tail], bl[head:len(bl)-tail])...)
	for _, l := range al[len(al)-tail:] {
		out = append(out, Line{Same, l})
	}
	return out
}

// middle diffs the changed part with a plain LCS table.
func middle(al, bl []string) []Line {
	n, m := len(al), len(bl)
	if n == 0 || m == 0 || n*m > maxCells {
		return replaceAll(al, bl)
	}
	// lcs[i*(m+1)+j] is the LCS length of al[i:] and bl[j:], filled
	// backwards so the walk below can go forwards in reading order.
	w := m + 1
	lcs := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if al[i] == bl[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	out := make([]Line, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case al[i] == bl[j]:
			out = append(out, Line{Same, al[i]})
			i++
			j++
		case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			out = append(out, Line{Removed, al[i]})
			i++
		default:
			out = append(out, Line{Added, bl[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, Line{Removed, al[i]})
	}
	for ; j < m; j++ {
		out = append(out, Line{Added, bl[j]})
	}
	return out
}

// split treats an empty text as no lines, so "" → "x" is one added line.
func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func replaceAll(a, b []string) []Line {
	out := make([]Line, 0, len(a)+len(b))
	for _, l := range a {
		out = append(out, Line{Removed, l})
	}
	for _, l := range b {
		out = append(out, Line{Added, l})
	}
	return out
}
