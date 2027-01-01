//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// under stores a task of the goal tests; parent nil = at the top.
func (r *handRig) under(key string, parent *taskmodel.Task) *taskmodel.Task {
	return r.put(key, taskmodel.StatusTodo, taskmodel.PriorityLow, func(k *taskmodel.Task) {
		if parent != nil {
			k.ParentTaskID = &parent.ID
		}
	})
}

func TestSubtree_TheTaskAndItsSubtasks(t *testing.T) {
	r := newHand(t)
	goal := r.under("DEMO-1", nil)
	child := r.under("DEMO-2", goal)
	grandchild := r.under("DEMO-3", child)
	other := r.under("DEMO-4", nil)
	got, err := r.events.Subtree(r.ctx, r.project, "DEMO-1")
	require.NoError(t, err)
	assert.Equal(t, map[bson.ObjectID]bool{goal.ID: true, child.ID: true, grandchild.ID: true}, got)

	in := func(k *taskmodel.Task) bool {
		t.Helper()
		ok, err := r.events.InSubtree(r.ctx, r.project, "DEMO-1", k.ID)
		require.NoError(t, err)
		return ok
	}
	assert.True(t, in(goal))
	assert.True(t, in(grandchild))
	assert.False(t, in(other))
	change := func(k *taskmodel.Task, set bson.M) {
		t.Helper()
		_, err := r.ses.Collection("tasks").UpdateOne(r.ctx, bson.M{"_id": k.ID}, bson.M{"$set": set})
		require.NoError(t, err)
	}
	change(child, bson.M{"parentTaskID": other.ID})
	assert.False(t, in(grandchild), "the one above was moved away")
	change(child, bson.M{"parentTaskID": goal.ID, "deletedAt": r.now})
	assert.False(t, in(grandchild), "a deleted one ends the way up")
	change(other, bson.M{"parentTaskID": other.ID})
	assert.False(t, in(other), "a task above itself ends the walk")
}

// However large the project, one check asks for the task and those above it, each by its id.
func TestInSubtree_ReadsOnlyTheWayUp(t *testing.T) {
	r := newHand(t)
	goal := r.under("DEMO-1", nil)
	child := r.under("DEMO-2", goal)
	grandchild := r.under("DEMO-3", child)
	for i := range 50 {
		r.under(fmt.Sprintf("DEMO-%d", 100+i), goal)
	}
	var asked []bson.ObjectID
	var other int
	client, err := mongo.Connect(options.Client().ApplyURI(dockermongo.SharedURI(t)).SetMonitor(&event.CommandMonitor{
		Started: func(_ context.Context, e *event.CommandStartedEvent) {
			if coll, ok := e.Command.Lookup("find").StringValueOK(); !ok || coll != "tasks" {
				return
			}
			if id, ok := e.Command.Lookup("filter", "_id").ObjectIDOK(); ok {
				asked = append(asked, id)
			} else {
				other++
			}
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, client.Disconnect(context.Background())) })
	events := storage.NewEvents(mg.NewSessionFromClient(client, r.ses.Collection("tasks").Database().Name()))

	ok, err := events.InSubtree(r.ctx, r.project, "DEMO-1", grandchild.ID)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, []bson.ObjectID{grandchild.ID, child.ID, goal.ID}, asked)
	assert.Zero(t, other, "no read of the project")
}
