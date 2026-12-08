package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Only open blockers are named; a done one and an unknown one are not.
func TestIndex_Blockers(t *testing.T) {
	open := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-30", Status: taskmodel.StatusInProgress}
	done := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-29", Status: taskmodel.StatusDone}
	sib := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-31", Status: taskmodel.StatusTodo}
	tk := &taskmodel.Task{
		ID: bson.NewObjectID(), Key: "HERO-35", Status: taskmodel.StatusTodo,
		DependsOn: []bson.ObjectID{open.ID, done.ID, bson.NewObjectID()},
		BlockedBy: []bson.ObjectID{sib.ID, open.ID},
	}
	idx := NewIndex([]*taskmodel.Task{open, done, sib, tk}, nil, utc.Now())
	assert.Equal(t, []string{"HERO-30", "HERO-31"}, idx.Blockers(tk))
	assert.Empty(t, idx.Blockers(open))
}

// BlockedCount follows the narrowing and only counts tasks with an open blocker.
func TestIndex_BlockedCount(t *testing.T) {
	p1, p2 := bson.NewObjectID(), bson.NewObjectID()
	open := &taskmodel.Task{ID: bson.NewObjectID(), Key: "A-1", ProjectID: p1, Status: taskmodel.StatusTodo}
	waits := &taskmodel.Task{ID: bson.NewObjectID(), Key: "A-2", ProjectID: p1, Status: taskmodel.StatusTodo, DependsOn: []bson.ObjectID{open.ID}}
	other := &taskmodel.Task{ID: bson.NewObjectID(), Key: "B-1", ProjectID: p2, Status: taskmodel.StatusTodo, DependsOn: []bson.ObjectID{open.ID}}
	idx := NewIndex([]*taskmodel.Task{open, waits, other}, nil, utc.Now())
	assert.Equal(t, 2, idx.BlockedCount(Filter{View: ViewAvailable}))
	assert.Equal(t, 1, idx.BlockedCount(Filter{View: ViewAvailable, ProjectID: p2.Hex()}))
}
