package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	taskviews "iamhero.dev/internal/task/views"
)

// The values in the detail column were drawn once: an agent changed the
// priority and the column kept the old one.
func TestPeekPanel_HeadRefreshesOnItsTaskPush(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"
	var b bytes.Buffer
	item := taskviews.TaskItem{ID: id, Key: "DEMO-2", Title: "<b>x</b>", Status: "todo", Priority: "medium"}
	require.NoError(t, PeekPanel(TaskRow{ID: id, Key: "DEMO-2", ProjectName: "Demo"}, item).Render(context.Background(), &b))
	html := b.String()
	require.Contains(t, html, `data-peek-task="`+id+`"`)
	require.Contains(t, html, `hx-get="/tasks/`+id+`/peek/head"`)
	require.Contains(t, html, "task-changed-"+id+" from:body")
	require.Contains(t, html, "|any|#peek-head form,", "an open editor holds the refresh")
	require.NotContains(t, html, "<b>x</b>")
}
