package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func renderReview(t *testing.T, act string) string {
	t.Helper()
	r := TaskRow{ID: "abc", Key: "HERO-1", Title: "<img src=x onerror=alert(1)>", StatusLabel: "review", StatusDot: "t-dot-other", Act: act, Age: "13d", AgeTitle: "In review since Dec 3"}
	b := ReviewTasks{Count: 1, Groups: []TaskGroup{{ProjectKey: "HERO", ProjectName: "Hero", Rows: []TaskRow{r}}}}
	var buf bytes.Buffer
	if act == "someday" {
		require.NoError(t, reviewSomeday(b).Render(context.Background(), &buf))
	} else {
		require.NoError(t, reviewToCheck(b, nil).Render(context.Background(), &buf))
	}
	return buf.String()
}

// To check rows are the shared task row: no second line under them, Done is
// the checkbox, Back to work is an icon in the flag column, the age sits in
// the due column.
func TestReviewToCheck_RowIsOneLine(t *testing.T) {
	out := renderReview(t, "check")

	require.Contains(t, out, `id="row-abc"`)
	require.Contains(t, out, "t-tt-act1")
	require.Contains(t, out, `hx-post="/review/check/abc/back"`)
	require.Contains(t, out, `aria-label="Back to work HERO-1"`)
	require.Contains(t, out, `13d`)
	require.NotContains(t, out, "t-row-decide")
	require.NotContains(t, out, "/review/check/abc/done")
	require.NotContains(t, out, "<img src=x")
}

// Someday rows: Do it and Drop are icons; the reason field is a hidden row
// that opens on the drop icon.
func TestReviewSomeday_DropOpensReasonRow(t *testing.T) {
	out := renderReview(t, "someday")

	require.Contains(t, out, "t-tt-act2")
	require.Contains(t, out, `hx-post="/review/someday/abc/promote"`)
	require.Contains(t, out, `data-reason-open="#drop-abc"`)
	require.Contains(t, out, `id="drop-abc" class="t-row-decide" hidden`)
	require.Contains(t, out, `hx-post="/review/someday/abc/drop"`)
}

// The live blocks re-fetch /review and pick themselves out with hx-select.
// Without hx-disinherit every boosted link inside (the row title) inherits
// that select, loads the task page, finds no such block in it and swaps in
// nothing: a click on a row left an empty screen.
func TestReviewBlocks_DoNotLeakSelectToRowLinks(t *testing.T) {
	for _, act := range []string{"check", "someday"} {
		out := renderReview(t, act)
		require.Contains(t, out, `hx-disinherit="hx-select hx-target hx-swap"`, act)
	}
}
