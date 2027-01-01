package views_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/views"
)

// Tab content and the Subtasks section wake on their own named push, not on
// every task change, so a comment does not make the whole page re-fetch.
func TestPanels_WakeOnTheirOwnPush(t *testing.T) {
	tab := func(name string) string {
		return renderComponent(t, views.TaskTabsSection(views.TaskItem{ID: dotTaskID}, name))
	}
	comments := tab("comments")
	assert.Contains(t, comments, `hx-get="/tasks/`+dotTaskID+`/tab/comments"`)
	assert.Contains(t, comments, "task-panel-comments-"+dotTaskID+" from:body")
	assert.Contains(t, comments, "task-panel from:body", "a recovered stream refreshes it once")
	assert.Contains(t, comments, `data-skip-while="task-panel task-changed|busy|#task-tabs"`, "typing a comment holds the push")

	assert.Contains(t, tab("related"), "task-panel-related-"+dotTaskID+" from:body")
	assert.Contains(t, tab("history"), "task-changed-"+dotTaskID+" from:body")

	subs := renderComponent(t, views.SubtaskSection(dotTaskID, nil))
	assert.Contains(t, subs, `hx-get="/tasks/`+dotTaskID+`/subtasks"`)
	assert.Contains(t, subs, "task-panel-subtasks-"+dotTaskID+" from:body")
	assert.Contains(t, subs, `data-skip-while="task-panel task-changed tiers-changed|busy|#subtask-section"`)
	assertDot(t, subs, "#subtask-section")
}
