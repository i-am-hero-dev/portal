package views_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// A subtask reads BLOCKED only while one of its blockers is open. A deleted
// blocker is not in the parent's list any more.
func TestSubtaskList_BlockedOnlyByAnOpenBlocker(t *testing.T) {
	for name, c := range map[string]struct {
		blockers []string // status of each; "deleted" = left out of the list
		want     int
	}{
		"none":              {nil, 0},
		"todo":              {[]string{model.StatusTodo}, 1},
		"in review":         {[]string{model.StatusReview}, 1},
		"done":              {[]string{model.StatusDone}, 0},
		"cancelled":         {[]string{model.StatusCancelled}, 0},
		"deleted":           {[]string{"deleted"}, 0},
		"all closed":        {[]string{model.StatusDone, model.StatusCancelled, "deleted"}, 0},
		"one of them open":  {[]string{model.StatusDone, "deleted", model.StatusTodo}, 1},
		"several, all open": {[]string{model.StatusTodo, model.StatusInProgress}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			waiting := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Title: "Paint the fence", Status: model.StatusTodo}
			list := []*model.Task{waiting}
			for _, status := range c.blockers {
				b := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Title: "Buy paint", Status: status}
				waiting.BlockedBy = append(waiting.BlockedBy, b.ID)
				if status != "deleted" {
					list = append(list, b)
				}
			}
			var buf bytes.Buffer
			require.NoError(t, views.SubtaskList("p", views.FromModels(list, views.Reader{})).Render(context.Background(), &buf))
			assert.Equal(t, c.want, bytes.Count(buf.Bytes(), []byte(">BLOCKED<")))
		})
	}
}

// A closed subtask waits for nothing, also while its blocker is open.
func TestSubtaskList_ClosedSubtaskIsNotBlocked(t *testing.T) {
	blocker := &model.Task{ID: bson.NewObjectID(), Status: model.StatusTodo}
	for _, status := range model.ClosedStatuses() {
		items := views.FromModels([]*model.Task{blocker, {ID: bson.NewObjectID(), Status: status, BlockedBy: []bson.ObjectID{blocker.ID}}}, views.Reader{})
		assert.False(t, items[1].IsBlocked, status)
	}
}
