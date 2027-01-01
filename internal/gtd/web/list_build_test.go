package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Subtasks follow their parent, projects become groups sorted by name.
func TestGroupByProject_NestsSubtasks(t *testing.T) {
	rows := []TaskRow{
		{ID: "a", ProjectKey: "B", ProjectName: "Beta"},
		{ID: "c", ProjectKey: "A", ProjectName: "Alpha", ParentID: "p", Subtask: true},
		{ID: "p", ProjectKey: "A", ProjectName: "Alpha"},
		{ID: "d", ProjectKey: "A", ProjectName: "Alpha"},
	}
	groups := groupByProject(rows, nil)
	require.Len(t, groups, 2)
	assert.Equal(t, "Alpha", groups[0].ProjectName)
	ids := make([]string, 0, len(groups[0].Rows))
	for _, r := range groups[0].Rows {
		ids = append(ids, r.ID)
	}
	assert.Equal(t, []string{"p", "c", "d"}, ids)
}

// Task titles are written by agents: markup must come out escaped.
func TestTaskRowItem_EscapesTitle(t *testing.T) {
	var buf bytes.Buffer
	r := TaskRow{ID: "1", Key: "X-1", Title: `<img src=x onerror=alert(1)><script>alert(2)</script>`, StatusLabel: "todo", StatusDot: "t-dot-todo"}
	require.NoError(t, TaskRowItem(r).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "<img")
	assert.NotContains(t, buf.String(), "<script>")
}

// A row shows its type marker, except for the default type (chore), which
// would be noise on most rows.
func TestTaskRowItem_TypeMark(t *testing.T) {
	cases := []struct {
		typ  string
		want bool
	}{{"bug", true}, {"feature", true}, {"chore", false}, {"", false}}
	for _, c := range cases {
		t.Run(c.typ, func(t *testing.T) {
			var buf bytes.Buffer
			r := TaskRow{ID: "1", Key: "X-1", Title: "t", Type: c.typ, StatusLabel: "todo", StatusDot: "t-dot-todo"}
			require.NoError(t, TaskRowItem(r).Render(context.Background(), &buf))
			assert.Equal(t, c.want, bytes.Contains(buf.Bytes(), []byte(`title="Bug"`)) || bytes.Contains(buf.Bytes(), []byte(`title="Feature"`)))
		})
	}
}

// A subtask whose parent is not listed is an orphan: it names its parent
// instead of drawing a corner that points at nothing. A blocker is a link.
func TestTaskRowItem_OrphanAndBlockers(t *testing.T) {
	rows := nestSubtasks([]TaskRow{
		{ID: "c", ParentID: "gone", ParentKey: "HERO-29", Subtask: true},
		{ID: "p"},
		{ID: "k", ParentID: "p", ParentKey: "HERO-1", Subtask: true},
	})
	require.Len(t, rows, 3)
	assert.True(t, rows[0].Orphan)
	assert.False(t, rows[2].Orphan, "nested under its listed parent")

	var buf bytes.Buffer
	r := rows[0]
	r.Key, r.Title, r.StatusLabel, r.StatusDot, r.Blockers = "HERO-30", "t", "todo", "t-dot-todo", []string{"HERO-31"}
	require.NoError(t, TaskRowItem(r).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), `href="/t/HERO-29"`)
	assert.Contains(t, buf.String(), `href="/t/HERO-31"`)
	assert.NotContains(t, buf.String(), "└")
}
