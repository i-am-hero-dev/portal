package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	projectmodel "iamhero.dev/internal/project/model"
)

// HERO-318: the contexts page lists plain tags only, with now/open counts;
// a hold on a key never hides its key:value tasks.
func TestPlainContexts_AndHoldIgnoresValues(t *testing.T) {
	w := &world{}
	p := w.project(projectmodel.TypeParallel, projectmodel.StatusActive)
	w.task(p, "A", tagged("computer"), valued("area", "softhobby"))
	w.task(p, "B", tagged("errands/hardware"))
	held := w.project(projectmodel.TypeParallel, projectmodel.StatusOnHold)
	w.task(held, "C", tagged("computer"))

	idx := NewIndex(w.tasks, w.projects, now).WithOnHold([]string{"area", "phone"})
	rows := idx.PlainContexts()
	byKey := map[string]ContextRow{}
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		byKey[r.Key] = r
		keys = append(keys, r.Key)
	}
	assert.Equal(t, []string{"area", "computer", "errands", "errands/hardware", "phone"}, keys,
		"held keys stay listed so they can be resumed; values never appear")
	require.Contains(t, byKey, "computer")
	assert.Equal(t, 1, byKey["computer"].Available)
	assert.Equal(t, 2, byKey["computer"].Open, "open counts the task in the paused project too")
	assert.Equal(t, 1, byKey["errands/hardware"].Depth)

	assert.ElementsMatch(t, []string{"A", "B"}, keysOf(idx.Apply(Filter{View: ViewAvailable})),
		"a hold on the key \"area\" does not hide the area:softhobby task")
}
