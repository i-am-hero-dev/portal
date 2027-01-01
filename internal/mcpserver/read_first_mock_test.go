package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/readfirst"
)

// The session gets the caller's text and at its end what to read first, built
// from the task and its comments; after a back it names the review, not its points.
func TestAssign_EndsWithWhatToReadFirst(t *testing.T) {
	r := newRig(t)
	epic, second := r.newTask("WORK-2", "the epic"), r.newTask("WORK-3", "the import")
	r.work.ParentTaskID, second.ParentTaskID = &epic.ID, &epic.ID
	r.has(epic)
	r.tasks.Service.EXPECT().ListSubtasks(mock.Anything, epic.ID.Hex()).RunAndReturn(func(context.Context, string) ([]*taskmodel.Task, error) { return tasksOf(r.work, second), nil }).Maybe()
	d := r.dispatches()
	back := &taskmodel.Comment{Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, Points: []taskmodel.ReviewPoint{{What: "it loses rows"}}}}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Once()
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return([]*taskmodel.Comment{back}, nil).Once()
	d.handsOut(r.work)
	d.handsOut(r.work)
	r.serve()
	args := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours, please"}

	r.must("assign_task", args)
	require.Len(t, d.told, 1)
	said, block, ok := strings.Cut(d.told[0], "\n\n")
	require.True(t, ok)
	assert.Equal(t, "yours, please", said)
	assert.LessOrEqual(t, utf8.RuneCountInString(block), readfirst.MaxChars)
	assert.True(t, strings.HasPrefix(block, `Read first: get_task {"task_key":"WORK-1","view":"brief"}.`), block)
	assert.Contains(t, block, "Epic: WORK-2.")
	assert.True(t, strings.HasSuffix(block, `WORK-3 — "the import" — todo`), block)
	assert.NotContains(t, block, "Scope", "no review yet")

	r.work.Assignment = nil
	r.must("assign_task", args)
	assert.Contains(t, d.told[1], "Scope: the open points of its newest review.")
	assert.NotContains(t, d.told[1], "loses rows", "it points at the data")
}

// The caller's text leaves room for what is added; a refused text records nothing.
func TestAssign_TextLeavesRoom(t *testing.T) {
	r := newRig(t)
	d := r.dispatches()
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Maybe()
	r.serve()
	args := func(text string) map[string]any {
		return map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": text}
	}
	assert.Contains(t, r.refused("assign_task", args(strings.Repeat("ї", 2991))), "the limit is 2990")
	assert.Contains(t, r.refused("assign_task", args(" \n")), "text is required")

	d.handsOut(r.work)
	r.must("assign_task", args(strings.Repeat("ї", 2990)))
}

// The brief view answers the last review, the newest spec review and a cut
// description; it takes no comment filters and no task out of reach.
func TestGetTask_Brief(t *testing.T) {
	r := newRig(t)
	epic := r.newTask("WORK-2", "the epic")
	r.has(epic)
	r.hasNot("DEMO-1")
	long := strings.Repeat("ї", 13000)
	r.work.ParentTaskID, r.work.Description = &epic.ID, long
	said := func(typ, body string) *taskmodel.Comment { return &taskmodel.Comment{Type: typ, Body: body} }
	comments := []*taskmodel.Comment{said("progress", "just chatter"), said("progress", "## Spec review (Codex)\n\nolder"), said("progress", "## Spec review (Codex)\n\nname the limits")}
	for _, what := range []string{"point 1", "point 2"} {
		comments = append(comments, &taskmodel.Comment{Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, Points: []taskmodel.ReviewPoint{{What: what}}}})
	}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(comments, nil)
	r.serve()

	text := r.must("get_task", map[string]any{"task_key": "WORK-1", "view": "brief"})
	var out mcpserver.TaskOut
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	require.NotNil(t, out.Brief)
	require.NotNil(t, out.Brief.Review)
	require.Len(t, out.Brief.Review.Points, 1)
	assert.Equal(t, "point 2", out.Brief.Review.Points[0].What)
	assert.Equal(t, 1, out.Brief.LeftOut.Reviews)
	for _, gone := range []string{"point 1", "just chatter", "older", "status_history", "claim_log"} {
		assert.NotContains(t, text, gone)
	}
	require.NotNil(t, out.Brief.SpecReview)
	assert.Contains(t, out.Brief.SpecReview.Body, "name the limits")
	assert.Equal(t, "WORK-2", out.Task.ParentKey)
	assert.Equal(t, 12001, utf8.RuneCountInString(out.Task.Description), "cut, with a mark")
	assert.Equal(t, []string{"description"}, out.Brief.LeftOut.Cut)

	var full mcpserver.TaskOut
	require.NoError(t, json.Unmarshal([]byte(r.must("get_task", map[string]any{"task_key": "WORK-1"})), &full))
	assert.Nil(t, full.Brief)
	assert.Len(t, full.Reviews, 2)
	assert.Equal(t, long, full.Task.Description)

	assert.Contains(t, r.refused("get_task", map[string]any{"task_key": "WORK-1", "view": "short"}), `view must be "brief"`)
	assert.Contains(t, r.refused("get_task", map[string]any{"task_key": "WORK-1", "view": "brief", "comments": true}), "leave out comments")
	assert.Contains(t, r.refused("get_task", map[string]any{"task_key": "DEMO-1", "view": "brief"}), "not found")
}
