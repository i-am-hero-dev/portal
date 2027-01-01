package web

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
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

// The page re-fetches itself and picks its blocks out with hx-select. Without
// hx-disinherit every boosted link inside (the row title) inherits that select,
// loads the task page, finds no such block in it and swaps in nothing: a click
// on a row left an empty screen. One request reads all the blocks.
func TestReviewPage_BlocksRefreshTogether(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, ReviewPage(nil, ReviewTasks{}, nil, nil, ReviewTasks{}).Render(context.Background(), &buf))
	out := buf.String()
	require.Equal(t, 1, strings.Count(out, `hx-get="/review"`))
	require.Contains(t, out, `<div id="review-live" class="flex flex-col gap-3" hx-get="/review" hx-select="#review-live" hx-swap="outerHTML" hx-disinherit="hx-select hx-target hx-swap"`)
}

// A row action of the review says that it comes from there, so the row in the
// answer is a review row again; on every other list it is a plain row.
func TestTaskRowItem_ActionsOfAReviewRowSayReview(t *testing.T) {
	r := TaskRow{ID: "abc", Key: "DEMO-1", ConfirmClose: "1 subtask still open: DEMO-2"}
	for act, urls := range map[string][]string{
		"check": {"checkoff?done=true&amp;review=1", "checkoff?confirm=1&amp;done=true&amp;review=1", "flag?on=true&amp;review=1"},
		"":      {"checkoff?done=true", "checkoff?confirm=1&amp;done=true", "flag?on=true"},
	} {
		r.Act = act
		var buf bytes.Buffer
		require.NoError(t, TaskRowItem(r).Render(context.Background(), &buf))
		for _, u := range urls {
			require.Contains(t, buf.String(), `hx-post="/tasks/abc/`+u+`"`, act)
		}
	}
}

func TestAsReviewRow_FollowsTheTaskStatus(t *testing.T) {
	now := time.Date(2026, 3, 14, 12, 0, 0, 0, time.UTC)
	handed := now.Add(-13 * 24 * time.Hour)
	for status, want := range map[string]TaskRow{
		taskmodel.StatusReview:     {Act: "check", Age: "13d", AgeTitle: "In review since Mar 1"},
		taskmodel.StatusSomeday:    {Act: "someday"},
		taskmodel.StatusInProgress: {},
		taskmodel.StatusDone:       {},
	} {
		var r TaskRow
		asReviewRow(&r, &taskmodel.Task{Status: status, LastStatusChangeAt: &handed}, now)
		require.Equal(t, want, r, status)
	}
}
