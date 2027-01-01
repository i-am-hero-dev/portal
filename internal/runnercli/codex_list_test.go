package runnercli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func cellsOf(n int) []string {
	out := make([]string, 0, n)
	for i := range n {
		out = append(out, fmt.Sprintf("event %d x late: it merges", i+1))
	}
	return out
}

func TestReviewPasses_KeepEveryCell(t *testing.T) {
	one := finding{Severity: "should", RootCause: "a", Cells: cellsOf(21)}
	l := passesOf(t, nil)
	require.Contains(t, l.next(listed(t, one), 0.1), "event 21 x late")
	require.Len(t, l.Findings[0].Cells, 21)

	one.Cells = cellsOf(22)
	l.next(listed(t, one), 0.1)
	require.Equal(t, 1, l.Passes[1].Changed, "the 22nd is new")
	require.False(t, l.Asked)
	last := l.next(listed(t, one), 0.1)
	require.True(t, l.Asked, "the same list again")
	require.Contains(t, last, "event 22 x late")
}

func TestReviewPasses_ManyFindingsEndNoSearch(t *testing.T) {
	causes := make([]string, 0, 45)
	for i := range 45 {
		causes = append(causes, fmt.Sprint("cause ", i+1))
	}
	l := passesOf(t, nil)
	p := l.next(found(causes[:40]...), 0.1)
	require.False(t, l.Asked, "below the price: one more look")
	require.Contains(t, p, `"root_cause":"cause 40"`)
	p = l.next(found(causes...), 0.1)
	require.False(t, l.Asked)
	require.Equal(t, 5, l.Passes[1].New)
	require.Contains(t, p, `"id":"F45"`)
	require.Contains(t, l.next("none", 0.1), `"root_cause":"cause 45"`, "the verdict is asked for with all of them")
}

// The list is cut to the size of a message only where it is written.
func TestFindingsJSON_SaysWhatHasNoRoom(t *testing.T) {
	long := strings.Repeat("a long text ", 60)
	l := passesOf(t, nil)
	one := finding{Severity: "should", RootCause: "a", Cells: make([]string, 0, 200)}
	for _, c := range cellsOf(200) {
		one.Cells = append(one.Cells, c+" "+long)
	}
	p := l.next(listed(t, one), 0.1)
	require.Contains(t, p, `"more_cells":180`)
	require.Contains(t, p, "belong to it too")
	require.Less(t, len(p), maxListText+3000)
	require.Len(t, l.Findings[0].Cells, 200)
	require.Greater(t, len(l.Findings[0].Cells[0]), 700, "it is kept whole")

	// The reviewer repeats it as it was shown: that is nothing new.
	again := finding{ID: "F1", Severity: "should", RootCause: "a", Cells: []string{clip(l.Findings[0].Cells[0], 500)}}
	l.next(listed(t, again), 0.1)
	require.True(t, l.Asked)

	all := make([]finding, 0, 300)
	for i := range 300 {
		all = append(all, finding{ID: fmt.Sprint("F", i+1), Severity: "nit", RootCause: long, Where: long, Fix: long})
	}
	all[299].Severity = "blocker"
	list := findingsJSON(all)
	require.Contains(t, list, `"id":"F300"`, "the worst comes first")
	require.Contains(t, list, "No room for these findings")
	require.True(t, strings.HasSuffix(list, ", F299"))
	require.Less(t, len(list), maxListText+3000)
}
