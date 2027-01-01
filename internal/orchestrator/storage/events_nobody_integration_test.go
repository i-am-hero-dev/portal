//go:build integration

package storage_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// nobody is what Nobody returns, as "KEY priority" in its order.
func (r *handRig) nobody() string {
	r.t.Helper()
	rows, err := r.events.Nobody(r.ctx, r.project, r.now.Add(time.Minute))
	require.NoError(r.t, err)
	out := make([]string, len(rows))
	for i, u := range rows {
		out[i] = fmt.Sprintf("%s %s", u.TaskKey, u.Priority)
	}
	return strings.Join(out, "; ")
}

// An older task with a higher priority is named before a newer one, in the order in
// which they go to a free session.
func TestNobody_InOrder(t *testing.T) {
	r := newHand(t)
	r.insert("tagHolds", bson.M{"tenantID": r.tenant, "key": "vendor"})
	now := r.now
	before, after := now.Add(-time.Hour), now.Add(5*time.Hour)
	put := func(key, priority string, created time.Time, change func(*taskmodel.Task)) *taskmodel.Task {
		return r.put(key, taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
			k.Priority, k.CreatedAt, k.Tags = priority, created, nil
			if change != nil {
				change(k)
			}
		})
	}
	put("DEMO-50", "critical", before, nil)
	put("DEMO-51", "high", now, nil)
	put("DEMO-52", "high", before, nil)
	put("DEMO-53", "low", before.Add(-time.Hour), nil)
	put("DEMO-54", "", before, nil)

	put("DEMO-60", "critical", before, func(k *taskmodel.Task) { k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: after} })
	put("DEMO-61", "critical", before, func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", AssignedAt: before, ExpiresAt: after}
	})
	put("DEMO-62", "critical", before, func(k *taskmodel.Task) { k.DeferUntil = &after })
	put("DEMO-63", "critical", before, func(k *taskmodel.Task) { k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: before}} })
	parent := put("DEMO-64", "critical", before, nil)
	put("DEMO-65", "low", before, func(k *taskmodel.Task) { k.ParentTaskID = &parent.ID })
	put("DEMO-66", "critical", before, func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{parent.ID} })
	put("DEMO-67", "critical", before, func(k *taskmodel.Task) { k.Reading = &taskmodel.Reading{ExpiresAt: after} })
	put("DEMO-68", "critical", before, func(k *taskmodel.Task) { k.ProjectID = bson.NewObjectID() })
	put("DEMO-69", "high", before, func(k *taskmodel.Task) { k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: before} })
	put("DEMO-71", "critical", before, func(k *taskmodel.Task) { k.Tags = []taskmodel.TagPair{{Key: "vendor"}} })
	put("DEMO-72", "high", before, func(k *taskmodel.Task) { k.Status, k.CreatedAt = taskmodel.StatusInProgress, before.Add(-time.Minute) })
	group := put("DEMO-73", "critical", before, func(k *taskmodel.Task) { k.DeferUntil = &after })
	put("DEMO-74", "critical", before, func(k *taskmodel.Task) { k.ParentTaskID = &group.ID })
	put("DEMO-75", "critical", before, func(k *taskmodel.Task) {
		k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: before, Ref: taskmodel.SplitRefPrefix + "x"}}
	})
	bound := put("DEMO-76", "critical", before, func(k *taskmodel.Task) { k.Status = taskmodel.StatusInProgress })
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "works", "taskID": bound.ID, "lastEventAt": now.Add(65 * time.Second)})
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "works", "taskID": bound.ID, "from": before})
	decided := put("DEMO-70", "critical", before, nil)
	r.insert("task_comments", bson.M{"tenantID": r.tenant, "taskID": decided.ID, "type": taskmodel.CommentDecision, "body": "One table or two?", "authorType": "agent", "createdAt": before})

	assert.Contains(t, r.nobody(), "DEMO-50 critical; DEMO-72 high; DEMO-52 high; DEMO-69 high; DEMO-51 high; DEMO-54 medium; DEMO-53 low; DEMO-65 low")
}

// Of a project whose tasks go one after another only the first is named.
func TestNobody_TheFirstOfASequence(t *testing.T) {
	r := newHand(t)
	_, err := r.ses.Collection("projects").UpdateByID(r.ctx, r.project, bson.M{"$set": bson.M{"type": "sequential"}})
	require.NoError(t, err)
	r.put("DEMO-81", taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.Number, k.Priority = 81, "low" })
	r.put("DEMO-82", taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.Number, k.Priority, k.CreatedAt = 82, "critical", r.now })
	assert.Equal(t, "DEMO-81 low", r.nobody())
}

// Approved work never stands before a critical task: the list of a run is cut to a length.
func TestNobody_CriticalLeadsApprovedWork(t *testing.T) {
	r := newHand(t)
	const head = "1111111111111111111111111111111111111111"
	low := r.put("DEMO-91", taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.Priority, k.Tags = "low", nil })
	r.put("DEMO-92", taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.Priority, k.Tags = "critical", nil })
	r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": low.ID, "taskKey": low.Key,
		"prs": bson.A{bson.M{"repo": "acme/app", "number": 1, "state": "open", "headSHA": head, "branch": "hero/DEMO-91"}}})
	r.insert("task_comments", bson.M{"tenantID": r.tenant, "taskID": low.ID, "createdAt": r.now, "review": bson.M{"verdict": taskmodel.ReviewOK, "sha": head}})
	assert.Equal(t, "DEMO-92 critical; DEMO-91 low", r.nobody())
}
