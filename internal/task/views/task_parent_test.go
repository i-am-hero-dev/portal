package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const parentXSS = `<img src=x onerror=alert(1)><script>alert(1)</script>`

// Parent titles are written by agents: the row and the picker must show
// them as text, never as live markup.
func TestTaskParent_EscapesAgentText(t *testing.T) {
	var b bytes.Buffer
	item := TaskItem{ID: "65f1a2b3c4d5e6f708192a3b", ParentTaskID: "65f1a2b3c4d5e6f708192a3c", ParentKey: "X-1", ParentTitle: parentXSS}
	require.NoError(t, TaskParentDisplay(item, false).Render(context.Background(), &b))
	require.NoError(t, ParentResults(item.ID, []ParentChoice{{ID: "65f1a2b3c4d5e6f708192a3c", Key: "X-2", Title: parentXSS, Status: "todo"}}, 1, true).Render(context.Background(), &b))
	html := b.String()
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>alert(1)")
	assert.Contains(t, html, "&lt;img src=x")
}

func TestTaskParent_DisplayAndPicker(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"
	var top, child bytes.Buffer
	require.NoError(t, TaskParentDisplay(TaskItem{ID: id}, false).Render(context.Background(), &top))
	assert.Contains(t, top.String(), "top level")
	assert.Contains(t, top.String(), `hx-get="/tasks/`+id+`/parent/edit"`)
	assert.Contains(t, top.String(), `id="help-parent"`, "the row carries its help sheet")

	require.NoError(t, TaskParentDisplay(TaskItem{ID: id, ParentTaskID: "65f1a2b3c4d5e6f708192a3c", ParentKey: "X-1", ParentTitle: "epic"}, true).Render(context.Background(), &child))
	assert.Contains(t, child.String(), `href="/tasks/65f1a2b3c4d5e6f708192a3c"`)

	assert.NotContains(t, top.String(), "autofocus", "no focus grab on page load")
	assert.Contains(t, child.String(), "autofocus", "back from the picker, focus returns to CHANGE")
	var res, none, capped bytes.Buffer
	require.NoError(t, ParentResults(id, make([]ParentChoice, 12), 30, false).Render(context.Background(), &capped))
	assert.Contains(t, capped.String(), "showing 12 of 30")
	require.NoError(t, ParentResults(id, nil, 0, false).Render(context.Background(), &none))
	assert.Contains(t, none.String(), "no matching task")
	require.NoError(t, ParentResults(id, nil, 0, true).Render(context.Background(), &res))
	assert.Contains(t, res.String(), "No parent: top level")
	assert.Contains(t, res.String(), `hx-post="/tasks/`+id+`/parent"`)
	assert.NotContains(t, res.String(), "[", "no hx-trigger filter expressions")
}
