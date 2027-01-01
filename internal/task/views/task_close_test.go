package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestTaskCloseControl_ByState(t *testing.T) {
	render := func(it TaskItem) string {
		var b bytes.Buffer
		require.NoError(t, TaskCloseControl(it).Render(context.Background(), &b))
		return b.String()
	}
	// no separate link next to the status (owner): the status editor's "Done…" opens the form
	assert.NotContains(t, render(TaskItem{ID: "a1", Status: "todo"}), "close as done")
	assert.NotContains(t, render(TaskItem{ID: "a1", Status: "done"}), "close as done")
	assert.Contains(t, render(TaskItem{ID: "a1", Status: "done", ClosedDirectly: true}), "· direct")
}

func TestClosedDirectly_OnlyWhenLastChangeIsAnAutoStepIntoDone(t *testing.T) {
	now := utc.Now()
	auto := model.StatusChange{From: "review", To: "done", Auto: true, ChangedAt: now}
	assert.True(t, closedDirectly(&model.Task{Status: "done", StatusHistory: []model.StatusChange{auto}}))
	// reopened afterwards: not done any more
	assert.False(t, closedDirectly(&model.Task{Status: "in_progress", StatusHistory: []model.StatusChange{auto, {From: "done", To: "in_progress"}}}))
	// done through the normal accept
	assert.False(t, closedDirectly(&model.Task{Status: "done", StatusHistory: []model.StatusChange{{From: "review", To: "done"}}}))
	assert.False(t, closedDirectly(&model.Task{Status: "done"}))
}

func TestStatusHistoryList_MarksAutoSteps(t *testing.T) {
	var b bytes.Buffer
	items := []StatusHistoryItem{{From: "todo", To: "in_progress", ChangedBy: "you", Reason: "shipped by hand", Auto: true, ChangedAt: utc.Now()}}
	require.NoError(t, StatusHistoryList(items).Render(context.Background(), &b))
	assert.Contains(t, b.String(), "AUTO")
	assert.Contains(t, b.String(), "shipped by hand")
}

// The explanation is user text: it must come out escaped in the form.
func TestTaskCloseForm_EscapesTheTypedText(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, TaskCloseForm(TaskItem{ID: "a1"}, CloseForm{Why: `<img src=x onerror=alert(1)>`, Msg: `<script>`, AskOpen: true}).Render(context.Background(), &b))
	assert.NotContains(t, b.String(), "<img src=x")
	assert.NotContains(t, b.String(), "<script>")
}
