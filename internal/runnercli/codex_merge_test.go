package runnercli

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func listed(t *testing.T, all ...finding) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"findings": all})
	require.NoError(t, err)
	return string(raw)
}

// A later pass shows that a known cause is worse than it was graded.
func TestReviewPasses_ALaterPassMakesAFindingWorse(t *testing.T) {
	first := finding{Severity: "should", RootCause: "the gate trusts the event", Where: "a.go:1", Cells: []string{"push x late: it waits"}, Fix: "wait"}
	for name, more := range map[string]finding{
		"by its id":         {ID: "f1", Severity: "Blocker", Cells: []string{"ok x late: it merges"}, Where: "b.go:2", Fix: "read it again"},
		"by its root cause": {Severity: "blocker", RootCause: "The gate trusts the event", Cells: []string{"ok x late: it merges"}, Where: "b.go:2", Fix: "read it again"},
	} {
		t.Run(name, func(t *testing.T) {
			l := passesOf(t, nil)
			l.next(listed(t, first), 0.1)
			p := l.next(listed(t, more), 0.1)
			require.False(t, l.Asked, "that is something new: one more look")
			require.Equal(t, []finding{{
				ID: "F1", Severity: "blocker", RootCause: first.RootCause, Where: "a.go:1; b.go:2",
				Cells: []string{"push x late: it waits", "ok x late: it merges"}, Fix: "read it again",
			}}, l.Findings)
			require.Contains(t, p, `"severity":"blocker"`)

			// The same again, or milder, is nothing new.
			last := l.next(listed(t, more, finding{ID: "F1", Severity: "nit"}), 0.1)
			require.True(t, l.Asked)
			require.Equal(t, "blocker", l.Findings[0].Severity)
			require.Contains(t, last, "1: 1 new, $0.10; 2: 0 new, 1 changed, $0.10; 3: 0 new, $0.10")
		})
	}
}

func TestReviewPasses_NothingIsLostUnderAnId(t *testing.T) {
	l := passesOf(t, nil)
	l.next(listed(t, finding{Severity: "nit", RootCause: "a"}), 0)
	l.next(listed(t, finding{ID: "F1", Severity: "should", RootCause: "a second one that took the id"}), 0)
	require.Len(t, l.Findings, 1)
	require.Equal(t, []string{"a second one that took the id"}, l.Findings[0].Cells)
	require.Contains(t, l.next(listed(t, finding{ID: "F7", Severity: "blocker"}), 0), "name it again with its root_cause", "an id that nobody has")
	require.False(t, l.Passes[2].Unread)

	// Only other words for the same are kept, and end the search.
	l = passesOf(t, nil)
	l.next(listed(t, finding{Severity: "should", RootCause: "a"}), 0)
	l.next(listed(t, finding{ID: "F1", Severity: "should", RootCause: "a in other words"}), 0)
	require.True(t, l.Asked)
	require.Equal(t, []string{"a in other words"}, l.Findings[0].Cells)
}

// The reviewer numbers its first findings itself, in any order: they stay apart. In a
// later pass such an id is one that the list does not have yet.
func TestReviewPasses_AnIdCountsOnlyWhenItWasShown(t *testing.T) {
	l := passesOf(t, nil)
	l.next(listed(t, finding{ID: "F2", Severity: "should", RootCause: "a", Fix: "fix a"}, finding{ID: "F1", Severity: "nit", RootCause: "b", Fix: "fix b"}), 0)
	require.Equal(t, []finding{{ID: "F1", Severity: "should", RootCause: "a", Fix: "fix a"}, {ID: "F2", Severity: "nit", RootCause: "b", Fix: "fix b"}}, l.Findings)

	l.next(listed(t, finding{Severity: "nit", RootCause: "c"}, finding{ID: "F3", Severity: "should", RootCause: "d"}, finding{ID: "F1", Severity: "blocker"}), 0)
	require.Len(t, l.Findings, 4)
	require.Equal(t, "nit", l.Findings[2].Severity)
	require.Equal(t, "blocker", l.Findings[0].Severity)
}
