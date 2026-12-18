package linediff_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/linediff"
)

func TestLines(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want []linediff.Line
	}{
		{"both empty", "", "", []linediff.Line{}},
		{"from empty", "", "x", []linediff.Line{{linediff.Added, "x"}}},
		{"to empty", "x", "", []linediff.Line{{linediff.Removed, "x"}}},
		{"same", "a\nb", "a\nb", []linediff.Line{{linediff.Same, "a"}, {linediff.Same, "b"}}},
		{
			"middle line changed", "a\nb\nc", "a\nB\nc",
			[]linediff.Line{{linediff.Same, "a"}, {linediff.Removed, "b"}, {linediff.Added, "B"}, {linediff.Same, "c"}},
		},
		{
			"line inserted", "a\nc", "a\nb\nc",
			[]linediff.Line{{linediff.Same, "a"}, {linediff.Added, "b"}, {linediff.Same, "c"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, linediff.Lines(tt.a, tt.b))
		})
	}
}

func TestLines_HugeInputFallsBackToReplace(t *testing.T) {
	a := strings.Repeat("a\n", 3000) + "end"
	b := strings.Repeat("b\n", 3000) + "end"
	got := linediff.Lines(a, b)
	assert.Len(t, got, 6001)
	assert.Equal(t, linediff.Removed, got[0].Op)
	assert.Equal(t, linediff.Added, got[len(got)-2].Op)
	assert.Equal(t, linediff.Line{Op: linediff.Same, Text: "end"}, got[len(got)-1], "the common tail stays a same line")
}

// A small edit in a long document stays precise: head and tail are cut
// before the table, so the size limit is never reached.
func TestLines_LongDocumentSmallEdit(t *testing.T) {
	lines := make([]string, 0, 5000)
	for i := range 5000 {
		lines = append(lines, strings.Repeat("x", i%7)+"line")
	}
	a := strings.Join(lines, "\n")
	lines[2500] = "changed"
	got := linediff.Lines(a, strings.Join(lines, "\n"))
	var changed []linediff.Line
	for _, l := range got {
		if l.Op != linediff.Same {
			changed = append(changed, l)
		}
	}
	assert.Equal(t, []linediff.Line{{linediff.Removed, strings.Split(a, "\n")[2500]}, {linediff.Added, "changed"}}, changed)
}

func TestLines_EdgeCases(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want []linediff.Line
	}{
		{
			"duplicate lines", "a\na\nb", "a\nb\nb",
			[]linediff.Line{{linediff.Same, "a"}, {linediff.Removed, "a"}, {linediff.Added, "b"}, {linediff.Same, "b"}},
		},
		{
			"trailing newline added", "a", "a\n",
			[]linediff.Line{{linediff.Same, "a"}, {linediff.Added, ""}},
		},
		{
			"all lines replaced", "a\nb", "c\nd",
			[]linediff.Line{{linediff.Removed, "a"}, {linediff.Removed, "b"}, {linediff.Added, "c"}, {linediff.Added, "d"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, linediff.Lines(tt.a, tt.b))
		})
	}
}

// Every diff must rebuild both texts, whatever path it took.
func TestLines_RebuildsBothTexts(t *testing.T) {
	pairs := [][2]string{
		{"a\nb\nc\nd", "a\nx\nc\ny\nd"},
		{strings.Repeat("a\n", 600) + "z", strings.Repeat("b\n", 600) + "z"}, // over the limit
		{"", "q"},
	}
	for _, p := range pairs {
		var from, to []string
		for _, l := range linediff.Lines(p[0], p[1]) {
			if l.Op != linediff.Added {
				from = append(from, l.Text)
			}
			if l.Op != linediff.Removed {
				to = append(to, l.Text)
			}
		}
		assert.Equal(t, p[0], strings.Join(from, "\n"))
		assert.Equal(t, p[1], strings.Join(to, "\n"))
	}
}
