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

// Startable is in order of priority and leaves out what a review sent back, also a back
// whose author nobody knows.
func TestStartable_InOrderAndWithoutBacks(t *testing.T) {
	r := newHand(t)
	// Who refused it is read with the task: the hand-out passes such a session over.
	r.put("DEMO-93", taskmodel.StatusInProgress, taskmodel.PriorityLow, func(k *taskmodel.Task) {
		k.Refusals = []taskmodel.Refusal{{SessionID: "one", At: r.now.Add(-time.Minute)}}
	})
	r.put("DEMO-94", taskmodel.StatusInProgress, taskmodel.PriorityHigh, nil)
	r.put("DEMO-95", taskmodel.StatusInProgress, taskmodel.PriorityMedium, nil)
	back, _ := r.back("DEMO-81", "")
	r.change(back, bson.M{"refusals": []taskmodel.Refusal{{SessionID: "one", At: r.now.Add(-30 * time.Second)}},
		"claimStarts": []taskmodel.ClaimStart{{ByID: "bob", At: r.now.Add(-10 * time.Second)}}})
	rows, err := r.events.Startable(r.ctx, r.project, r.now)
	require.NoError(t, err)
	var keys []string
	for i := range rows {
		keys = append(keys, rows[i].Key)
	}
	require.Equal(t, []string{"DEMO-94", "DEMO-95", "DEMO-93"}, keys)
	u := orchestrator.NewWork(&rows[2])
	assert.False(t, u.Can("one"))
	assert.True(t, u.Can("two"))
}

// An assignment whose time ran out holds nothing: the work is offered again.
func TestStartable_AnExpiredAssignmentIsNobodys(t *testing.T) {
	r := newHand(t)
	r.put("DEMO-90", taskmodel.StatusTodo, taskmodel.PriorityHigh, func(k *taskmodel.Task) { k.Assignment = r.given("one", r.now.Add(-time.Second)) })
	r.put("DEMO-91", taskmodel.StatusTodo, taskmodel.PriorityHigh, func(k *taskmodel.Task) { k.Assignment = r.given("one", r.now.Add(time.Hour)) })
	rows, err := r.events.Startable(r.ctx, r.project, r.now)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "DEMO-90", rows[0].Key)
}

// A lost message is one of the hand-out's own assignment that is active, unclaimed and has
// no stored message. A note that a person typed does not make it ours.
func TestUnsentWork(t *testing.T) {
	r := newHand(t)
	ours := func(change func(a *taskmodel.Assignment)) *taskmodel.Assignment {
		a := r.given("one", r.now.Add(time.Hour))
		a.Note, a.ByID = orchestrator.WorkNote, orchestrator.HandOutActor
		if change != nil {
			change(a)
		}
		return a
	}
	put := func(key string, a *taskmodel.Assignment) *taskmodel.Task {
		return r.put(key, taskmodel.StatusInProgress, taskmodel.PriorityMedium, func(t *taskmodel.Task) { t.Assignment = a })
	}
	put("DEMO-1", ours(nil))
	sent := ours(nil)
	put("DEMO-2", sent)
	id, err := bson.ObjectIDFromHex(sent.MessageID)
	require.NoError(t, err)
	r.insert("agent_messages", bson.M{"_id": id, "tenantID": r.tenant, "sessionID": "one"})
	barred := ours(nil) // its message was given up and the assignment stayed: it is sent again
	put("DEMO-7", barred)
	bid, err := bson.ObjectIDFromHex(barred.MessageID)
	require.NoError(t, err)
	r.insert("agent_messages", bson.M{"_id": bid, "tenantID": r.tenant, "sessionID": "one", "recalledAt": r.now, "barrier": true})
	put("DEMO-3", ours(func(a *taskmodel.Assignment) { a.ByID = "bob" }))
	put("DEMO-4", ours(func(a *taskmodel.Assignment) { a.ExpiresAt = r.now.Add(-time.Second) }))
	claimed := put("DEMO-5", ours(nil))
	r.change(claimed, bson.M{"claim": bson.M{"actorID": "mallory", "expiresAt": r.now.Add(time.Hour)}})
	// It cannot be started any more: it is still listed, so that its assignment is taken back.
	blocked := put("DEMO-6", ours(nil))
	r.change(blocked, bson.M{"questions": []taskmodel.Question{{ID: "Q1", AskedAt: r.now}}})

	rows, err := r.events.UnsentWork(r.ctx, r.project, r.now)
	require.NoError(t, err)
	var keys []string
	for _, u := range rows {
		assert.True(t, u.Work && u.Unsent)
		keys = append(keys, u.Task.Key)
	}
	assert.ElementsMatch(t, []string{"DEMO-1", "DEMO-6", "DEMO-7"}, keys)
}

func TestReadyNow(t *testing.T) {
	for name, tc := range map[string]struct {
		set   func(r *handRig, k *taskmodel.Task) bson.M
		ready bool
	}{
		"nothing": {func(*handRig, *taskmodel.Task) bson.M { return bson.M{"title": "same"} }, true},
		"assigned": {func(r *handRig, _ *taskmodel.Task) bson.M {
			return bson.M{"assignment": r.given("one", r.now.Add(time.Hour))}
		}, true},
		"question": {func(r *handRig, _ *taskmodel.Task) bson.M {
			return bson.M{"questions": []taskmodel.Question{{ID: "Q1", AskedAt: r.now}}}
		}, false},
		"defer": {func(r *handRig, _ *taskmodel.Task) bson.M { return bson.M{"deferUntil": r.now.Add(24 * time.Hour)} }, false},
		"dependency": {func(r *handRig, _ *taskmodel.Task) bson.M {
			dep := r.put("DEMO-70", taskmodel.StatusTodo, taskmodel.PriorityLow, nil)
			return bson.M{"dependsOn": []bson.ObjectID{dep.ID}}
		}, false},
		"handed over": {func(*handRig, *taskmodel.Task) bson.M { return bson.M{"status": taskmodel.StatusReview} }, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.put("DEMO-90", taskmodel.StatusInProgress, taskmodel.PriorityMedium, nil)
			r.change(k, tc.set(r, k))
			var fresh taskmodel.Task
			require.NoError(t, r.ses.Collection("tasks").FindOne(r.ctx, bson.M{"_id": k.ID}).Decode(&fresh))
			ready, err := r.events.ReadyNow(r.ctx, &fresh, r.now)
			require.NoError(t, err)
			assert.Equal(t, tc.ready, ready)
		})
	}
}

// The list of a run says which of them have only their text to settle.
func TestNobody_ATextThatWasSentBack(t *testing.T) {
	r := newHand(t)
	back := func(key string) *taskmodel.Task {
		return r.put(key, taskmodel.StatusTodo, taskmodel.PriorityHigh, func(k *taskmodel.Task) {
			k.Reading = &taskmodel.Reading{ID: bson.NewObjectID(), Hash: k.TextHash(), SessionID: "reader", StartedAt: r.now, ExpiresAt: r.now, Outcome: taskmodel.ReadingBack, AnsweredAt: &r.now}
		})
	}
	back("DEMO-90")
	r.change(back("DEMO-91"), bson.M{"description": "settled"})
	rows, err := r.events.Nobody(r.ctx, r.project, r.now)
	require.NoError(t, err)
	got := map[string]bool{}
	for _, u := range rows {
		got[u.TaskKey] = u.Settle
	}
	assert.True(t, got["DEMO-90"])
	assert.False(t, got["DEMO-91"])
}
