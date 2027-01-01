package views_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/views"
)

// The room is a tab of the card; the card's nav fetches its badges right
// after it is drawn and refreshes on a comment or room line of this task.
func TestTabNav_RoomTabAndBadgeLoader(t *testing.T) {
	item := views.TaskItem{ID: dotTaskID, Key: "HERO-7"}
	out := renderComponent(t, views.TaskTabsSection(item, "comments"))
	assert.Contains(t, out, `hx-get="/tasks/`+dotTaskID+`/tab/room"`)
	assert.Contains(t, out, `id="task-tab-nav"`)
	assert.Contains(t, out, `hx-get="/tasks/`+dotTaskID+`/tab/nav?active=comments" hx-trigger="load"`)
	assert.Contains(t, out, "room-line-HERO-7 from:body")
	assert.Contains(t, out, "task-panel-comments-"+dotTaskID+" from:body")

	room := renderComponent(t, views.TaskTabsSection(item, "room"))
	assert.Contains(t, room, `hx-get="/tasks/`+dotTaskID+`/room?embed=1"`, "the room panel loads into the tab")
}

// The nav answer has the badges and no loader (it would load itself again).
func TestTaskTabNav_Badges(t *testing.T) {
	item := views.TaskItem{ID: dotTaskID, Key: "HERO-7"}
	out := renderComponent(t, views.TaskTabNav(item, "history", map[string]int{"room": 3, "comments": 120}))
	assert.Contains(t, out, `<span class="t-tab-badge tabular-nums" aria-hidden="true">3</span>`)
	assert.Contains(t, out, `<span class="sr-only">3 new room lines since you last opened this tab</span>`)
	assert.Contains(t, out, ">99+</span>")
	assert.NotContains(t, out, `hx-trigger="load"`)

	open := renderComponent(t, views.TaskTabNav(item, "room", map[string]int{"comments": 1}))
	assert.Contains(t, open, `<b aria-current="true">room</b>`)
	assert.Contains(t, open, "1 new comment since")
}

func TestIsTaskTab(t *testing.T) {
	for _, ok := range []string{"comments", "room", "history", "related"} {
		assert.True(t, views.IsTaskTab(ok))
	}
	assert.False(t, views.IsTaskTab("x\"><script>"))
}
