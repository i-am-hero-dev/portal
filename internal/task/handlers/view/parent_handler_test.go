package view

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// The picker never offers the task itself, anything below it (a cycle) or
// its current parent, and narrows by key or title.
func TestParentChoices_ExcludesBranchAndCurrentParent(t *testing.T) {
	now := time.Now()
	mk := func(key, title string, parent *taskmodel.Task, age time.Duration) *taskmodel.Task {
		tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Title: title, UpdatedAt: now.Add(-age)}
		if parent != nil {
			tk.ParentTaskID = &parent.ID
		}
		return tk
	}
	epic := mk("A-1", "Epic", nil, 5*time.Hour)
	self := mk("A-2", "Moving task", epic, 4*time.Hour)
	child := mk("A-3", "Its child", self, 3*time.Hour)
	grand := mk("A-4", "Its grandchild", child, 2*time.Hour)
	other := mk("A-5", "Other epic", nil, 1*time.Hour)
	newer := mk("A-6", "Third epic", nil, 0)
	all := []*taskmodel.Task{epic, self, child, grand, other, newer}

	got, total := parentChoices(self, all, "")
	assert.Equal(t, 2, total)
	keys := make([]string, 0, len(got))
	for _, c := range got {
		keys = append(keys, c.Key)
	}
	assert.Equal(t, []string{"A-6", "A-5"}, keys, "newest first; no self, child, grandchild or current parent")

	byTitle, _ := parentChoices(self, all, " OTHER EPIC ")
	assert.Len(t, byTitle, 1)
	assert.Equal(t, "A-5", byTitle[0].Key)
	byKey, _ := parentChoices(self, all, "a-6")
	assert.Len(t, byKey, 1)
}
