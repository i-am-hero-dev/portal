//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Every kind of event, and what looks like one and is none.
func TestWake_Events(t *testing.T) {
	r := newHand(t)
	now := r.now
	own := bson.NewObjectID()
	r.insert("api_tokens", bson.M{"_id": own, "tenantID": r.tenant, "runID": "r1", "runRole": "orchestrator", "projectID": r.project.Hex()})
	put := func(key, status string, change func(*taskmodel.Task)) *taskmodel.Task {
		tk := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: r.tenant, ProjectID: r.project, Key: key, Status: status, CreatedAt: now.Add(-48 * time.Hour)}
		change(tk)
		r.insert("tasks", tk)
		return tk
	}
	none := func(*taskmodel.Task) {}
	past, before := now.Add(time.Second), now.Add(-time.Hour)
	moved := func(from, to, by string) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) {
			k.StatusHistory = []taskmodel.StatusChange{{From: from, To: to, ChangedBy: by, ChangedAt: now}}
		}
	}

	put("DEMO-20", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.CreatedAt = now })
	blocker := put("DEMO-21", taskmodel.StatusDone, moved(taskmodel.StatusReview, taskmodel.StatusDone, "bob"))
	open := put("DEMO-22", taskmodel.StatusInProgress, none)
	put("DEMO-23", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{blocker.ID} })
	put("DEMO-24", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{blocker.ID, open.ID} })
	put("DEMO-25", taskmodel.StatusTodo, moved(taskmodel.StatusReview, taskmodel.StatusTodo, "bob"))
	put("DEMO-26", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{SessionID: "s1", AssignedAt: before, ExpiresAt: past}
	})
	put("DEMO-27", taskmodel.StatusReview, func(k *taskmodel.Task) { k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "carol", ExpiresAt: past} })
	put("DEMO-34", taskmodel.StatusDone, func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedAt: before}}
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "carol", StartedAt: before.Add(-time.Hour), ExpiresAt: past}
	})
	put("DEMO-35", taskmodel.StatusDone, func(k *taskmodel.Task) { // closed after the review ran out
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedAt: past.Add(time.Second)}}
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "carol", StartedAt: before, ExpiresAt: past}
	})
	put("DEMO-28", taskmodel.StatusInProgress, func(k *taskmodel.Task) {
		k.Questions = []taskmodel.Question{{ID: "q1", AnsweredAt: &past, Answer: "yes"}, {ID: "q2", AnsweredAt: &past, AnsweredWith: taskmodel.AnswerChat}, {ID: "q3", AnsweredAt: &past, AnsweredWith: taskmodel.AnswerAgreed}}
	})
	put("DEMO-29", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.DeferUntil = &past })
	talk := put("DEMO-30", taskmodel.StatusReview, none)
	comment := func(k *taskmodel.Task, kind, author string, more bson.M) {
		doc := bson.M{"_id": bson.NewObjectIDFromTimestamp(past), "tenantID": r.tenant, "taskID": k.ID, "type": kind, "authorID": author, "createdAt": past}
		for key, v := range more {
			doc[key] = v
		}
		r.insert("task_comments", doc)
	}
	comment(talk, "review", "", bson.M{"review": bson.M{"verdict": "back"}})
	comment(talk, string(taskmodel.CommentCommand), "", nil)
	comment(open, "note", "", nil)
	comment(talk, string(taskmodel.CommentDecision), "codex", nil)
	r.insert("agent_stalls", bson.M{"tenantID": r.tenant, "sessionID": "s7", "taskKey": "DEMO-22", "detectedAt": past})
	r.insert("agent_stalls", bson.M{"tenantID": r.tenant, "sessionID": "s8", "taskKey": "DEMOS-1", "detectedAt": past})
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "s1", "endedAt": past})
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "from": before, "to": now})
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "s9", "endedAt": past, "closed": true})
	readAt := func(reading *taskmodel.Reading) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) { k.Reading = reading }
	}
	put("DEMO-40", taskmodel.StatusTodo, readAt(&taskmodel.Reading{ExpiresAt: now.Add(9 * time.Hour), Outcome: taskmodel.ReadingReady, AnsweredAt: &past}))
	put("DEMO-41", taskmodel.StatusTodo, readAt(&taskmodel.Reading{ExpiresAt: past, Outcome: taskmodel.ReadingBack, AnsweredAt: &past}))
	put("DEMO-42", taskmodel.StatusTodo, readAt(&taskmodel.Reading{ExpiresAt: past}))
	put("DEMO-43", taskmodel.StatusTodo, readAt(&taskmodel.Reading{ExpiresAt: now.Add(9 * time.Hour)}))
	// Its own doing is no news, nor is another tenant.
	put("DEMO-31", taskmodel.StatusDone, moved(taskmodel.StatusReview, taskmodel.StatusDone, own.Hex()+"#abc"))
	put("DEMO-32", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.CreatedAt, k.CreatedBy = now, &taskmodel.Creator{ID: own.Hex()} })
	put("DEMO-33", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.CreatedAt, k.TenantID = now, r.tenant+"-bob" })

	got := r.coreSee(coreQuery{since: now.Add(-time.Minute), until: now.Add(time.Minute), sessions: []string{"s1"}})
	for _, want := range []string{
		"ready DEMO-20", "closed DEMO-21 done", "ready DEMO-23", "back DEMO-25 todo", "untaken DEMO-26 s1", "no-verdict DEMO-27", "no-verdict DEMO-34",
		"answer DEMO-28 q1", "ready DEMO-29", "verdict DEMO-30 back", "command DEMO-30", "position DEMO-30", "stuck DEMO-22 s7", "idle s1",
		"read DEMO-40 ready", "read DEMO-41 back", "unread DEMO-42",
	} {
		assert.True(t, coreHas(got, want), "%s in %v", want, got)
	}
	all := " " + strings.Join(got, " | ") + " "
	for _, not := range []string{"DEMO-24", "q2", "q3", "DEMOS-1", "s9", "DEMO-31", "DEMO-32", "DEMO-33", "no-verdict DEMO-35", "DEMO-43", "verdict DEMO-41", "command DEMO-22"} {
		assert.NotContains(t, all, not)
	}
}
