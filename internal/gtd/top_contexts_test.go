package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// valued adds a key:value tag.
func valued(key, value string) func(*taskmodel.Task) {
	return func(t *taskmodel.Task) { t.Tags = append(t.Tags, taskmodel.TagPair{Key: key, Value: value}) }
}

func keysOfTags(tc []TagCount) []string {
	out := make([]string, 0, len(tc))
	for _, c := range tc {
		out = append(out, c.Key)
	}
	return out
}

// HERO-317: key:value tags never count, the busiest plain tags come first,
// ties by name, zero rows are dropped, the list is cut at n.
func TestTopContexts_PlainTagsBusiestFirst(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	w.task(p, "A", tagged("computer"), valued("repo", "iamhero"))
	w.task(p, "B", tagged("computer", "gpu-box"))
	w.task(p, "C", tagged("errands/hardware"), valued("person", "sasha"))
	w.task(p, "D", tagged("disk"))
	w.task(p, "E", valued("repo", "iamhero"), valued("area", "ACME"))
	held := w.project(projectmodel.TypeParallel, projectmodel.StatusOnHold)
	w.task(held, "F", tagged("admin-ui")) // open but not available: no row

	idx := NewIndex(w.tasks, w.projects, now)
	got, total := idx.TopContexts(10)
	assert.Equal(t, []string{"computer", "disk", "errands", "errands/hardware", "gpu-box"}, keysOfTags(got))
	assert.Equal(t, 2, got[0].Available)
	assert.Equal(t, 6, total, "admin-ui counts as a context in use, though nothing is available")

	two, _ := idx.TopContexts(2)
	assert.Equal(t, []string{"computer", "disk"}, keysOfTags(two), "cut at n, ties by name")
}
