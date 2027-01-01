package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func someday(t *taskmodel.Task) { t.Status = taskmodel.StatusSomeday }

// HERO-147: a someday idea is in no working view, only in the someday view;
// it does not block its parent; a dependency on it still blocks.
func TestSomeday_OutOfWorkingViews(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	idea := w.task(p, "IDEA", someday, flagged, due(now))
	w.task(p, "WORK")
	parent := w.task(p, "PARENT")
	w.task(p, "SUB", child(parent), someday)
	w.task(p, "AFTER", dependsOn(idea))

	assert.ElementsMatch(t, []string{"WORK", "PARENT"}, w.keys(Filter{View: ViewAvailable}))
	for _, v := range []string{ViewToday, ViewFlagged, ViewOverdue, ViewDueSoon, ViewCompleted} {
		assert.NotContains(t, w.keys(Filter{View: v}), "IDEA", v)
	}
	assert.NotContains(t, w.keys(Filter{View: ViewAll}), "IDEA")
	assert.ElementsMatch(t, []string{"IDEA", "SUB"}, w.keys(Filter{View: ViewSomeday}))
	assert.Equal(t, Progress{Open: 3}, NewIndex(w.tasks, w.projects, now).ProjectProgress()[p.ID.Hex()])
}

// In a sequential project a someday task is not the step everyone waits on.
func TestSomeday_SkippedInSequence(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeSequential, projectmodel.StatusActive)
	w.task(p, "IDEA", someday)
	w.task(p, "NEXT")
	assert.Equal(t, []string{"NEXT"}, w.keys(Filter{View: ViewAvailable}))
}

// HERO-149: the to_check view holds exactly the tasks in status review.
func TestToCheck_ReviewTasks(t *testing.T) {
	w := &world{}
	p := w.project("", "")
	w.task(p, "WAIT", func(t *taskmodel.Task) { t.Status = taskmodel.StatusReview })
	w.task(p, "TODO")
	w.task(p, "DONE", done)
	assert.Equal(t, []string{"WAIT"}, w.keys(Filter{View: ViewToCheck}))
	assert.Equal(t, 1, NewIndex(w.tasks, w.projects, now).Counts()[ViewToCheck])
}
