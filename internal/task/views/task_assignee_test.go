package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A display name is written by the person themself: it must never come out
// as live markup in the display or in the picker.
func TestTaskAssignee_EscapesNames(t *testing.T) {
	evil := `<img src=x onerror=alert(1)>`
	item := TaskItem{ID: "6b245e34fbb7c79cb50d4f0a", AssigneeID: "u1", AssigneeName: evil}

	var b bytes.Buffer
	require.NoError(t, TaskAssigneeDisplay(item).Render(context.Background(), &b))
	require.NoError(t, TaskAssigneeEdit(item, []PersonOption{{ID: "u1", Name: evil}}).Render(context.Background(), &b))
	assert.NotContains(t, b.String(), "<img")
	assert.Contains(t, b.String(), "&lt;img")
}

func TestTaskAssignee_UnassignedAndPicker(t *testing.T) {
	item := TaskItem{ID: "6b245e34fbb7c79cb50d4f0a"}
	var b bytes.Buffer
	require.NoError(t, TaskAssigneeDisplay(item).Render(context.Background(), &b))
	assert.Contains(t, b.String(), "unassigned")

	b.Reset()
	item.AssigneeID = "u2"
	require.NoError(t, TaskAssigneeEdit(item, []PersonOption{{ID: "u1", Name: "Alice"}, {ID: "u2", Name: "Bob"}}).Render(context.Background(), &b))
	assert.Contains(t, b.String(), `value="u2" selected`)
	assert.Contains(t, b.String(), `data-change-submit`)
}
