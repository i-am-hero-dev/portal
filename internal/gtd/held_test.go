package gtd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestIndex_Hold(t *testing.T) {
	at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := &projectmodel.Project{ID: bson.NewObjectID(), Status: projectmodel.StatusActive}
	add := func(key string, edit func(*taskmodel.Task)) *taskmodel.Task {
		tk := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: key, Status: taskmodel.StatusTodo}
		if edit != nil {
			edit(tk)
		}
		return tk
	}
	open := add("DEMO-1", nil)
	onHold := func(tk *taskmodel.Task) { tk.PutOnHold() }
	lifted := (&taskmodel.HeldReason{Kind: taskmodel.HeldTask, TaskID: open.ID}).ID()
	for name, c := range map[string]struct {
		task            *taskmodel.Task
		next, startable bool
	}{
		"nothing":      {add("DEMO-2", nil), true, true},
		"on hold":      {add("DEMO-3", onHold), false, true},
		"an open task": {add("DEMO-6", func(tk *taskmodel.Task) { tk.DependsOn = []bson.ObjectID{open.ID}; tk.PutOnHold() }), false, false},
		"a way around": {add("DEMO-7", func(tk *taskmodel.Task) { tk.DependsOn, tk.HeldPassed = []bson.ObjectID{open.ID}, []string{lifted} }), true, true},
	} {
		t.Run(name, func(t *testing.T) {
			idx := NewIndex([]*taskmodel.Task{open, c.task}, []*projectmodel.Project{p}, at)
			assert.Equal(t, c.next, idx.Available(c.task))
			assert.Equal(t, c.startable, idx.Startable(c.task))
			f, back, blocked := Filter{View: ViewAvailable}, 1, 1
			if c.next {
				back, blocked = 0, 0
			}
			assert.Len(t, idx.HeldBack(f), back)
			assert.Equal(t, blocked, idx.BlockedCount(f))
		})
	}
}

// A task on hold is in the list and the count of hold, and in no list of the
// status it goes back to.
func TestIndex_HeldIsNotToCheck(t *testing.T) {
	at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := &projectmodel.Project{ID: bson.NewObjectID(), Status: projectmodel.StatusActive, CreatedAt: at}
	review := func(key string) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: key, Status: taskmodel.StatusReview}
	}
	ready, held := review("DEMO-1"), review("DEMO-2")
	held.PutOnHold()
	idx := NewIndex([]*taskmodel.Task{ready, held}, []*projectmodel.Project{p}, at)
	for name, c := range map[string]struct {
		filter Filter
		want   []*taskmodel.Task
	}{
		"to check":            {Filter{View: ViewToCheck}, []*taskmodel.Task{ready}},
		"hold":                {Filter{View: ViewHold}, []*taskmodel.Task{held}},
		"all in hold":         {Filter{View: ViewAll, Status: taskmodel.StatusHold}, []*taskmodel.Task{held}},
		"all in review":       {Filter{View: ViewAll, Status: taskmodel.StatusReview}, []*taskmodel.Task{ready}},
		"typed in the search": {Filter{View: ViewAll, Search: "status:hold"}, []*taskmodel.Task{held}},
	} {
		assert.Equal(t, c.want, idx.Apply(c.filter), name)
	}
	assert.Equal(t, 1, idx.Counts()[ViewToCheck])
	assert.Equal(t, 1, idx.Counts()[ViewHold])
}
