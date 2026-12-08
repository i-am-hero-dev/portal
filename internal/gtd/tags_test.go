package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// tagged returns an option that sets the task's tag keys.
func tagged(keys ...string) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) {
		for _, k := range keys {
			t.Tags = append(t.Tags, taskmodel.TagPair{Key: k})
		}
	}
}

// nestedWorld: one active project with a parent-tag task, two child-tag
// tasks and a look-alike tag that must not count as a child.
func nestedWorld() *world {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	w.task(p, "ERR", tagged("errands"))
	w.task(p, "HW", tagged("errands/hardware"))
	w.task(p, "BOTH", tagged("errands/hardware", "errands/post"))
	w.task(p, "X", tagged("errandsx"))
	return w
}

func TestFilter_ParentTagIncludesChildren(t *testing.T) {
	w := nestedWorld()
	assert.ElementsMatch(t, []string{"ERR", "HW", "BOTH"}, w.keys(Filter{View: ViewAvailable, Tag: "errands"}))
	assert.ElementsMatch(t, []string{"HW", "BOTH"}, w.keys(Filter{View: ViewAvailable, Tag: "errands/hardware"}))
}

func TestTagCounts_RollUpOncePerTask(t *testing.T) {
	w := nestedWorld()
	counts := NewIndex(w.tasks, w.projects, now).TagCounts()
	assert.Equal(t, 3, counts["errands"], "BOTH has two child tags but counts once for the parent")
	assert.Equal(t, 2, counts["errands/hardware"])
	assert.Equal(t, 1, counts["errands/post"])
	assert.Equal(t, 1, counts["errandsx"])
}

func TestOnHold_HidesTaggedActions(t *testing.T) {
	w := nestedWorld()
	idx := NewIndex(w.tasks, w.projects, now).WithOnHold([]string{"errands/hardware"})
	got := keysOf(idx.Apply(Filter{View: ViewAvailable}))
	assert.ElementsMatch(t, []string{"ERR", "X"}, got, "any held tag blocks the task, even with another active tag")
}

func TestOnHold_ParentHoldsChildren(t *testing.T) {
	w := nestedWorld()
	idx := NewIndex(w.tasks, w.projects, now).WithOnHold([]string{"errands"})
	assert.ElementsMatch(t, []string{"X"}, keysOf(idx.Apply(Filter{View: ViewAvailable})))

	rows := map[string]TagCount{}
	for _, tc := range idx.SortedTags() {
		rows[tc.Key] = tc
	}
	assert.True(t, rows["errands"].OnHold)
	assert.True(t, rows["errands/hardware"].ParentHeld)
	assert.False(t, rows["errands/hardware"].OnHold)
	assert.Equal(t, 0, rows["errands"].Available)
}

func TestSortedTags_ChildrenFollowParent(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	w.task(p, "A", tagged("errands-x", "errands/hardware", "errands", "home"))
	keys := make([]string, 0, 4)
	for _, tc := range NewIndex(w.tasks, w.projects, now).SortedTags() {
		keys = append(keys, tc.Key)
	}
	assert.Equal(t, []string{"errands", "errands/hardware", "errands-x", "home"}, keys)
}

func keysOf(tasks []*taskmodel.Task) []string {
	out := make([]string, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, t.Key)
	}
	return out
}
