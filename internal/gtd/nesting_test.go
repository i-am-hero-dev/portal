package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// under returns an option that makes the task a child of parent.
func under(parent *taskmodel.Task) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) { t.ParentTaskID = &parent.ID }
}

func TestAvailable_OnlyLeavesOfDeepTreeAreActions(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	root := w.task(p, "ROOT")
	mid := w.task(p, "MID", under(root))
	w.task(p, "LEAF", under(mid))
	w.task(p, "SIB", under(root))
	assert.ElementsMatch(t, []string{"LEAF", "SIB"}, w.keys(Filter{View: ViewAvailable}))
}

func TestAvailable_DeferredGrandparentBlocksLeaf(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	root := w.task(p, "ROOT", at(now.AddDate(0, 0, 3)))
	mid := w.task(p, "MID", under(root))
	w.task(p, "LEAF", under(mid))
	assert.Empty(t, w.keys(Filter{View: ViewAvailable}))
}

func TestAvailable_WaitingActionGroupBlocksItsTree(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	first := w.task(p, "FIRST")
	root := w.task(p, "ROOT")
	mid := w.task(p, "MID", under(root), func(t *taskmodel.Task) { t.DependsOn = append(t.DependsOn, first.ID) })
	w.task(p, "LEAF", under(mid))
	assert.ElementsMatch(t, []string{"FIRST"}, w.keys(Filter{View: ViewAvailable}))

	done(first)
	assert.ElementsMatch(t, []string{"LEAF"}, w.keys(Filter{View: ViewAvailable}))
}

func TestAvailable_SequentialProjectUsesTopAncestor(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeSequential, projectmodel.StatusActive)
	one := w.task(p, "ONE")
	mid := w.task(p, "MID", under(one))
	w.task(p, "LEAF1", under(mid))
	two := w.task(p, "TWO")
	w.task(p, "LEAF2", under(two))
	assert.ElementsMatch(t, []string{"LEAF1"}, w.keys(Filter{View: ViewAvailable}),
		"a deep leaf of step one is available; nothing of step two is")
}
