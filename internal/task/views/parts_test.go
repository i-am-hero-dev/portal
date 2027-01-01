package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every card of a group has exactly one empty place on a fresh page, and the
// group's own element does not share an id with a card.
func TestPartGroups_PlacesOnTheFreshPage(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"
	item := TaskItem{ID: id, Key: "DEMO-1", Title: "x", Status: "todo", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	var b bytes.Buffer
	require.NoError(t, TaskDetailPage(item, nil, nil, true).Render(context.Background(), &b))
	require.NoError(t, TaskSheet(SheetData{TaskID: id, Tab: "activity"}).Render(context.Background(), &b))
	page := b.String()
	// A failed group must not hide a question that waits for an answer.
	assert.Contains(t, page, `id="task-questions" hx-get="/tasks/`+id+`/questions" hx-trigger="load"`)
	for group, parts := range PartGroups() {
		assert.Equal(t, 1, strings.Count(page, `id="task-`+group+`"`), group)
		assert.Contains(t, page, `hx-get="/tasks/`+id+`/parts/`+group+`" hx-trigger="load"`)
		assert.NotEmpty(t, groupFail[group], group)
		for _, p := range parts {
			assert.NotEmpty(t, p.Name, p.Slot)
			assert.Equal(t, 1, strings.Count(page, `id="`+p.Slot+`"`), p.Slot)
			assert.NotContains(t, page, `hx-get="`+p.URL(id)+`" hx-trigger="load`, "%s is asked for only with its group", p.Slot)
		}
	}
}
