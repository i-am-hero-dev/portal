//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A new task that nobody holds says so; an epic whose subtask waits is not one.
func TestBetween_WhichReadyTasksNobodyHolds(t *testing.T) {
	r := newHand(t)
	made := func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusSomeday, To: taskmodel.StatusTodo, ChangedBy: "bob", ActorType: "user", ChangedAt: r.now}}
	}
	r.put("DEMO-81", taskmodel.StatusTodo, "", made)
	r.put("DEMO-83", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		made(k)
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "two", MessageID: "m", ExpiresAt: r.now.Add(time.Hour)}
	})
	epic := r.put("DEMO-86", taskmodel.StatusTodo, "", made)
	r.put("DEMO-87", taskmodel.StatusHold, "", func(k *taskmodel.Task) { k.ParentTaskID = &epic.ID })
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Since: r.now.Add(-time.Minute), Until: r.now.Add(time.Minute)})
	require.NoError(t, err)
	unheld := map[string]bool{}
	for _, e := range events {
		if e.Kind == model.EventReady {
			unheld[e.TaskKey] = e.Unheld
		}
	}
	assert.True(t, unheld["DEMO-81"])
	assert.False(t, unheld["DEMO-83"], "it is assigned")
	assert.False(t, unheld["DEMO-86"], "its subtask waits")
}
