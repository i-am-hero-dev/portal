package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// merge_tasks hands the ids of the named tasks to the merger and answers the
// target.
func TestMCP_MergeTasks(t *testing.T) {
	r := newRig(t)
	dup := r.newTask("WORK-2", "duplicate")
	r.has(dup)
	merger := mcpmocks.NewMerger(t)
	r.cfg.Merger = merger
	merger.EXPECT().Merge(mock.Anything, r.work.ID.Hex(), []string{dup.ID.Hex()}).Return(r.work, nil).Once()
	r.serve()

	assert.Contains(t, r.must("merge_tasks", map[string]any{"target_key": "WORK-1", "source_keys": []string{"WORK-2"}}), `"key":"WORK-1"`)
}

// parent_key goes to the mover ("" detaches); without it the move is not asked
// for, and what the mover refuses is said.
func TestUpdateTask_ParentKeyMovesAndDetaches(t *testing.T) {
	r := newRig(t)
	epic, sub := r.newTask("WORK-2", "epic"), r.newTask("WORK-3", "step")
	r.has(epic, sub)
	mover := mcpmocks.NewParentMover(t)
	r.cfg.Mover = mover
	moves := func(s *taskmodel.Task, to string, parent *taskmodel.Task) {
		mover.EXPECT().Update(mock.Anything, s.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
			return in.ParentTaskID != nil && *in.ParentTaskID == to
		})).RunAndReturn(func(context.Context, string, *task.UpdateInput) (*taskmodel.Task, error) {
			s.ParentTaskID = nil
			if parent != nil {
				s.ParentTaskID = &parent.ID
			}
			return s, nil
		}).Once()
	}
	moves(sub, epic.ID.Hex(), epic)
	r.updates(sub, func(in *task.UpdateInput) bool { return in.ParentTaskID == nil }, nil)
	mover.EXPECT().Update(mock.Anything, epic.ID.Hex(), mock.Anything).Return(nil, errx.Validation("a task cannot move under its own subtask")).Once()
	moves(sub, "", nil)
	r.serve()
	update := func(key, field, value string) map[string]any { return map[string]any{"task_key": key, field: value} }

	assert.Contains(t, r.must("update_task", update("WORK-3", "parent_key", "WORK-2")), `"parent_key":"WORK-2"`)
	assert.Contains(t, r.must("update_task", update("WORK-3", "title", "renamed")), `"parent_key":"WORK-2"`)
	assert.Contains(t, r.refused("update_task", update("WORK-2", "parent_key", "WORK-3")), "own subtask")
	assert.NotContains(t, r.must("update_task", update("WORK-3", "parent_key", "")), `"parent_key"`)
}

// What the tool can tell is wrong (an unknown dependency, a scenario list or a
// run scope that the service refuses on a check) is refused before the mover or
// an update is asked for; the rest is one call that the mover refuses whole.
func TestUpdateTask_RefusedFieldLeavesParentAlone(t *testing.T) {
	r := newRig(t)
	epic, sub := r.newTask("WORK-2", "epic"), r.newTask("WORK-3", "step")
	r.has(epic, sub)
	r.hasNot("NOPE-999")
	mover := mcpmocks.NewParentMover(t)
	r.cfg.Mover = mover
	r.tasks.ScenarioEditor.EXPECT().CheckScenarios(mock.Anything, sub.ID.Hex(), []task.ScenarioInput{{Text: "not gherkin"}}).Return(errx.Validation("not Gherkin")).Once()
	r.tasks.RunScopeEditor.EXPECT().CheckRunScope(mock.Anything, []taskmodel.RunScopeEntry{{Project: "NOPE"}}, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ []taskmodel.RunScopeEntry, exists func(context.Context, string) bool) error {
			assert.True(t, exists(ctx, "WORK"))
			assert.False(t, exists(ctx, "NOPE"), "only projects that the caller sees exist")
			return errx.Validation("run scope: no project NOPE")
		}).Once()
	mover.EXPECT().Update(mock.Anything, sub.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.Status != nil && in.Source != nil && in.ParentTaskID != nil
	})).Return(nil, errx.Validation("source: an invalid address")).Once()
	r.serve()

	for want, field := range map[string]map[string]any{
		"not found":       {"depends_on": []string{"NOPE-999"}},
		"not Gherkin":     {"scenarios": []map[string]any{{"text": "not gherkin"}}},
		"no project NOPE": {"run_scope": []map[string]any{{"project": "NOPE"}}},
		"invalid":         {"status": "in_progress", "source": map[string]any{"kind": "meeting", "url": "ftp://bad"}},
	} {
		field["task_key"], field["parent_key"] = "WORK-3", "WORK-2"
		assert.Contains(t, r.refused("update_task", field), want)
	}
}
