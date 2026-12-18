package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// The task page counts subtasks with the same rule as the lists: three done
// and one cancelled is 3/3 on both, never 3/4.
func TestSubtaskSection_CancelledLeftOutOfProgress(t *testing.T) {
	items := []views.TaskItem{
		{ID: "a", Key: "HERO-1", Title: "a", Status: model.StatusDone},
		{ID: "b", Key: "HERO-2", Title: "b", Status: model.StatusDone},
		{ID: "c", Key: "HERO-3", Title: "c", Status: model.StatusDone},
		{ID: "d", Key: "HERO-4", Title: "d", Status: model.StatusCancelled},
	}
	var buf bytes.Buffer
	require.NoError(t, views.SubtaskSection("p", items).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, ">3/3<")
	assert.Contains(t, out, "3 of 3 done")
	assert.NotContains(t, out, "3/4")
	_, afterSeg, found := strings.Cut(out, "t-seg")
	require.True(t, found, "the bar is rendered")
	seg, _, _ := strings.Cut(afterSeg, "</span>")
	assert.Equal(t, 3, strings.Count(seg, "<i"), "one segment per counted subtask")
	assert.Equal(t, 3, strings.Count(seg, `class="on"`), "all of them filled")

	var want model.SubtaskCount
	for _, it := range items {
		want.Add(it.Status, 1)
	}
	assert.Equal(t, model.SubtaskCount{Done: 3, Total: 3}, want, "what the list queries report for the same subtasks")
}

// Only cancelled subtasks: no bar at all.
func TestSubtaskSection_AllCancelledShowsNoBar(t *testing.T) {
	items := []views.TaskItem{{ID: "a", Key: "HERO-1", Title: "a", Status: model.StatusCancelled}}
	var buf bytes.Buffer
	require.NoError(t, views.SubtaskSection("p", items).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "t-seg")
}
