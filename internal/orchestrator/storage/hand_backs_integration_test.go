//go:build integration

package storage_test

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestUnheldBacks_WhatWaits(t *testing.T) {
	r := newHand(t)
	open := r.put("DEMO-90", taskmodel.StatusTodo, taskmodel.PriorityMedium, nil)
	var waiting []string
	put := func(key string, set bson.M) *taskmodel.Task {
		k, _ := r.back(key, "")
		if set != nil {
			r.change(k, set)
		}
		waiting = append(waiting, key)
		return k
	}
	until := r.now.Add(time.Hour)
	put("DEMO-81", bson.M{"questions": []taskmodel.Question{{ID: "Q1", Text: "which one?"}}})
	put("DEMO-82", bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress})
	put("DEMO-83", bson.M{"dependsOn": []bson.ObjectID{open.ID}})
	r.change(open, bson.M{"parentTaskID": put("DEMO-84", nil).ID})
	r.insert("agent_runs", bson.M{"tenantID": r.tenant, "taskID": put("DEMO-85", nil).ID, "state": "running", "live": true})
	put("DEMO-86", bson.M{"claim": taskmodel.Claim{ActorID: "tok", ExpiresAt: until}})
	put("DEMO-87", bson.M{"reviewHold": taskmodel.ReviewHold{ID: bson.NewObjectID(), ExpiresAt: until}})
	put("DEMO-88", bson.M{"status": taskmodel.StatusDone})
	r.decision(put("DEMO-89", nil))
	r.reports(put("DEMO-91", nil), strings.Repeat("a", 40), r.now)
	put("DEMO-92", bson.M{"deferUntil": r.now.Add(24 * time.Hour)})
	put("DEMO-93", bson.M{"prdReview": taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: r.now}})
	put("DEMO-94", bson.M{"status": taskmodel.StatusReview})
	put("DEMO-95", bson.M{"assignment": r.given("two", until)}) // somebody else gave it
	r.back("DEMO-99", "one")                                    // the one that waits for nothing
	got := r.unheld("one", "two")
	for _, key := range waiting {
		assert.NotContains(t, got, key)
	}
	require.Contains(t, got, "DEMO-99")
	require.NotNil(t, got["DEMO-99"].Author)
	assert.Equal(t, "one", got["DEMO-99"].Author.SessionID)
}

// Only a refusal after the back counts.
func TestUnheldBacks_Refused(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "")
	r.change(k, bson.M{"refusals": []taskmodel.Refusal{{SessionID: "one", At: r.now}, {SessionID: "two", At: r.now.Add(-time.Hour)}}})
	assert.Equal(t, []string{"one"}, r.unheld("one", "two")["DEMO-81"].Refused)
}

// The stored messages of a back are its tries. An active assignment of the hand-out without
// its message is listed as unsent; with it, the task has somebody.
func TestUnheldBacks_TriesAndUnsent(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "")
	u := r.unheld("one", "two")["DEMO-81"]
	require.Empty(t, u.Tries)
	sent := func(id bson.ObjectID, session string) {
		r.insert("agent_messages", bson.M{"_id": id, "tenantID": r.tenant, "sessionID": session, "step": orchestrator.StepOf(id)})
	}
	old, _ := u.MessageIDs("two") // stored before ids carried their own time: no step
	r.insert("agent_messages", bson.M{"_id": old, "tenantID": r.tenant, "sessionID": "two"})
	sent(u.NewMessageID("one"), "one")
	sent(u.NewMessageID("one"), "one")
	sent(u.NewMessageID("two"), "two")
	assert.Equal(t, map[string]int{"one": 2, "two": 2}, r.unheld("one", "two")["DEMO-81"].Tries)

	a := r.given("one", r.now.Add(time.Hour))
	message := u.NewMessageID("one")
	a.MessageID = message.Hex()
	r.change(k, bson.M{"assignment": a})
	got := r.unheld("one", "two")["DEMO-81"]
	assert.True(t, got.Unsent)
	r.change(k, bson.M{"assignment.expiresAt": r.now.Add(-time.Second)})
	got = r.unheld("one", "two")["DEMO-81"]
	require.NotNil(t, got.Task, "one that ran out holds nothing")
	assert.False(t, got.Unsent)
	r.change(k, bson.M{"assignment.expiresAt": r.now.Add(time.Hour)})
	sent(message, "one")
	assert.NotContains(t, r.unheld("one", "two"), "DEMO-81")
}

// A barrier or a message taken back before anybody got it is no try; one a runner writes is.
func TestUnheldBacks_ABarredIDIsNoTry(t *testing.T) {
	r := newHand(t)
	r.back("DEMO-81", "")
	u := r.unheld("one")["DEMO-81"]
	kept := func(more bson.M) {
		id := u.NewMessageID("one")
		m := bson.M{"_id": id, "tenantID": r.tenant, "sessionID": "one", "recalledAt": r.now, "step": orchestrator.StepOf(id)}
		maps.Copy(m, more)
		r.insert("agent_messages", m)
	}
	kept(bson.M{"barrier": true})
	kept(nil)
	assert.Empty(t, r.unheld("one")["DEMO-81"].Tries)
	kept(bson.M{"leaseUntil": utc.Now().Add(time.Hour)})
	assert.Equal(t, map[string]int{"one": 1}, r.unheld("one")["DEMO-81"].Tries)
}

// A hand-over ends the back; the next back is another one, with messages of its own.
func TestUnheldBacks_ASecondBack(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "")
	first := r.unheld("one")["DEMO-81"]
	r.reports(k, strings.Repeat("a", 40), r.now.Add(-20*time.Second))
	assert.NotContains(t, r.unheld("one"), "DEMO-81", "it was handed over again")
	r.says(k, taskmodel.ReviewBack, r.now.Add(-10*time.Second))
	second := r.unheld("one")["DEMO-81"]
	require.NotNil(t, second.Task)
	assert.NotEqual(t, first.Verdict, second.Verdict)
}
