//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A task waits for a session that is busy while another one goes free: the moves
// name both.
func TestMoves_WhatWaitsAndWhoIsFree(t *testing.T) {
	r := newHand(t)
	now, before := r.now, r.now.Add(-time.Hour)
	listed := []string{"busy", "s1", "idle", "turn", "asks", "reads", "gone", "next", "off", "sick", "done"}
	handed := func(key, status, session string, change func(*taskmodel.Task)) {
		r.put(key, status, "", func(k *taskmodel.Task) {
			k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: session, AssignedAt: before, ExpiresAt: now.Add(5 * time.Hour)}
			if change != nil {
				change(k)
			}
		})
	}
	session := func(id string, more bson.M) { r.open(id, more) }
	held := r.put("DEMO-20", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: now.Add(5 * time.Hour)}
	})
	session("busy", bson.M{"taskID": held.ID})
	session("s1", bson.M{"endedAt": now.Add(time.Second)})
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "from": before, "to": now})
	session("idle", nil)
	session("turn", bson.M{"endedAt": nil})
	session("asks", nil)
	session("reads", nil)
	session("gone", bson.M{"closed": true})
	session("next", nil)
	session("off", bson.M{"channelSeenAt": before.Add(-time.Hour), "lastEventAt": before})
	session("sick", bson.M{"deliveryProblem": "no-socket"})
	session("done", nil)
	handed("DEMO-21", taskmodel.StatusTodo, "busy", nil)
	handed("DEMO-22", taskmodel.StatusInProgress, "busy", func(k *taskmodel.Task) { // sent back by a review
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: before}
	})
	handed("DEMO-23", taskmodel.StatusInProgress, "busy", func(k *taskmodel.Task) {
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: now.Add(5 * time.Hour)}
	})
	handed("DEMO-24", taskmodel.StatusHold, "busy", nil)
	handed("DEMO-25", taskmodel.StatusTodo, "turn", nil)
	handed("DEMO-26", taskmodel.StatusTodo, "next", nil)
	handed("DEMO-27", taskmodel.StatusTodo, "busy", func(k *taskmodel.Task) { k.ProjectID = bson.NewObjectID() })
	handed("DEMO-32", taskmodel.StatusSomeday, "busy", nil)
	handed("DEMO-33", taskmodel.StatusTodo, "busy", func(k *taskmodel.Task) {
		k.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: now}
	})
	handed("DEMO-34", taskmodel.StatusTodo, "busy", func(k *taskmodel.Task) { k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: before}} })
	handed("DEMO-35", taskmodel.StatusDone, "done", nil)
	handed("DEMO-28", taskmodel.StatusTodo, "unlisted", nil)
	r.put("DEMO-29", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.Questions = []taskmodel.Question{{ID: "Q1", SessionID: "asks", AskedAt: before}}
	})
	r.put("DEMO-30", taskmodel.StatusReview, "", func(k *taskmodel.Task) {
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "x", SessionID: "reads", StartedAt: before, ExpiresAt: now.Add(5 * time.Hour)}
	})

	moves, err := r.events.Moves(r.ctx, r.project, listed, now.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, []orchestrator.Handed{{TaskKey: "DEMO-21", SessionID: "busy"}, {TaskKey: "DEMO-22", SessionID: "busy"}}, moves.Tasks)
	assert.Equal(t, []string{"s1", "idle", "done"}, moves.Free)
	free, err := r.events.Free(r.ctx, listed, now.Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, []string{"s1", "idle", "done"}, free, "the same without a task to move")

	// Nobody is free: there is nowhere to move it.
	for _, id := range []string{"s1", "idle", "done"} {
		_, err = r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": id}, bson.M{"$set": bson.M{"taskID": held.ID}})
		require.NoError(t, err)
	}
	moves, err = r.events.Moves(r.ctx, r.project, listed, now.Add(time.Minute))
	require.NoError(t, err)
	assert.Empty(t, moves.Free)
}
