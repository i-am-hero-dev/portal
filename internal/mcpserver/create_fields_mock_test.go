package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// creates expects one create that check accepts, of a task that gets this key.
func (r *rig) creates(key string, check func(in *task.CreateInput) bool) *taskmodel.Task {
	made := r.newTask(key, "made")
	r.tasks.Service.EXPECT().Create(mock.Anything, mock.MatchedBy(check)).RunAndReturn(func(_ context.Context, in *task.CreateInput) (*taskmodel.Task, error) {
		made.Title, made.Description, made.DeferReason = in.Title, in.Description, in.DeferReason
		return made, nil
	}).Once()
	return made
}

// create_task tries every tag: the valid ones are set, the refused ones are named
// together, and the message says that the task exists.
func TestMCP_CreateTask_AllValidTagsSetRefusedNamedTogether(t *testing.T) {
	r := newRig(t)
	made := r.creates("WORK-2", func(*task.CreateInput) bool { return true })
	for tag, err := range map[string]error{"bad tag!": errx.Validation("bad key"), "home": nil, "also bad!": errx.Validation("bad key"), "errands": nil} {
		r.tasks.Service.EXPECT().SetTag(mock.Anything, made.ID.Hex(), tag, "").Return(made, err).Once()
	}
	text := r.serve().refused("create_task", map[string]any{"project_key": "WORK", "title": "tagged", "tags": []string{"bad tag!", "home", "also bad!", "errands"}})
	for _, want := range []string{"task WORK-2 was created with its other tags", "bad tag!", "also bad!"} {
		assert.Contains(t, text, want)
	}
}

// A deferral keeps its reason through the tools: passed to the service, read back,
// cleared with the date, and what the service refuses is said.
func TestMCP_DeferReason(t *testing.T) {
	r := newRig(t)
	r.noComments()
	made := r.creates("WORK-2", func(in *task.CreateInput) bool {
		return in.DeferUntil == "2099-12-20" && in.DeferReason == "needs a day of prod logs"
	})
	until := timeAt("2099-12-20T00:00:00Z")
	made.DeferUntil = &until
	r.has(made)
	r.updates(made, func(in *task.UpdateInput) bool { return in.DeferUntil != nil && *in.DeferUntil == "" }, func() { made.DeferUntil, made.DeferReason = nil, "" })
	r.tasks.Service.EXPECT().Update(mock.Anything, made.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.DeferUntil == nil && in.DeferReason != nil && *in.DeferReason == "why"
	})).Return(nil, task.ErrDeferReasonNoDate).Once()
	r.serve()

	r.must("create_task", map[string]any{"project_key": "WORK", "title": "read the logs", "defer_until": "2099-12-20", "defer_reason": "needs a day of prod logs"})
	assert.Contains(t, r.must("get_task", map[string]any{"task_key": "WORK-2"}), `"defer_reason":"needs a day of prod logs"`)
	assert.NotContains(t, r.must("update_task", map[string]any{"task_key": "WORK-2", "defer_until": ""}), "defer_reason")
	assert.Contains(t, r.refused("update_task", map[string]any{"task_key": "WORK-2", "defer_reason": "why"}), "needs a defer date")
}

// A defer date after the due date is the service's refusal: the tools pass both
// dates on and say it, on create and on update.
func TestMCP_DeferAfterDue(t *testing.T) {
	r := newRig(t)
	r.tasks.Service.EXPECT().Create(mock.Anything, mock.MatchedBy(func(in *task.CreateInput) bool {
		return in.DeferUntil == "2099-06-01" && in.DueAt == "2099-01-01"
	})).Return(nil, task.ErrDeferAfterDue).Once()
	r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.DeferUntil != nil && *in.DeferUntil == "2099-06-01"
	})).Return(nil, task.ErrDeferAfterDue).Once()
	r.serve()

	const refusal = "after the due date"
	assert.Contains(t, r.refused("create_task", map[string]any{"project_key": "WORK", "title": "too late", "defer_until": "2099-06-01", "due_at": "2099-01-01"}), refusal)
	assert.Contains(t, r.refused("update_task", map[string]any{"task_key": "WORK-1", "defer_until": "2099-06-01"}), refusal)
}
