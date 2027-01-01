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
	"iamhero.dev/pkg/actor"
)

// A decision of Claude on a task that is handed over in the same minute, with a
// reviewer free: every event of the task names the decision that waits for Codex,
// until it is answered.
func TestWake_ADecisionGoesToTheOtherModel(t *testing.T) {
	r := newHand(t)
	say := func(task *taskmodel.Task, author, body string, at time.Time) string {
		id := bson.NewObjectIDFromTimestamp(at)
		r.insert("task_comments", bson.M{"_id": id, "tenantID": r.tenant, "taskID": task.ID, "type": taskmodel.CommentDecision, "authorType": actor.TypeAgent, "authorID": author, "body": body, "createdAt": at})
		return id.Hex()
	}
	// events returns those of half a minute from at, by kind.
	events := func(at time.Time) map[model.EventKind]model.Event {
		got, err := r.events.Between(r.ctx, &orchestrator.EventQuery{
			ProjectID: r.project, ProjectKey: "DEMO", Sessions: []string{"s1", "codex-rev"}, Reviewers: []string{"codex-rev"},
			Since: at.Add(-time.Second), Until: at.Add(30 * time.Second),
		})
		require.NoError(t, err)
		out := map[model.EventKind]model.Event{}
		for _, e := range got {
			assert.Equal(t, "DEMO-2", e.TaskKey)
			out[e.Kind] = e
		}
		return out
	}
	waits := func(c, by, of string) *model.Undecided { return &model.Undecided{CommentID: c, By: by, Waits: of} }
	move := func(task *taskmodel.Task, from, to string, at time.Time, set bson.M, asked taskmodel.Question) {
		set["status"] = to
		_, err := r.ses.Collection("tasks").UpdateByID(r.ctx, task.ID, bson.M{"$set": set, "$push": bson.M{"questions": asked,
			"statusHistory": taskmodel.StatusChange{From: from, To: to, ChangedAt: at, ChangedBy: "bob"}}})
		require.NoError(t, err)
	}
	const review, progress = taskmodel.StatusReview, taskmodel.StatusInProgress
	at := r.now
	task := r.put("DEMO-2", review, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: progress, To: review, ChangedBy: "bob", ChangedAt: at.Add(-3 * time.Hour)}}
	})
	c := say(task, "bob#s1", "A or B? I would take A.", at)
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "codex-rev", "endedAt": at})
	got := events(at)
	require.Len(t, got, 2)
	assert.Equal(t, waits(c, "Claude", "Codex"), got[model.EventPosition].Undecided)
	assert.Equal(t, waits(c, "Claude", "Codex"), got[model.EventReviewer].Undecided)
	assert.Equal(t, "codex-rev", got[model.EventReviewer].SessionID)

	// The owner answered another question, and the task is handed over again.
	at = at.Add(time.Minute)
	move(task, progress, review, at, bson.M{}, taskmodel.Question{ID: "Q1", Text: "Which name?", Answer: "Blue", AnsweredAt: &at, Positions: []taskmodel.Position{{CommentID: bson.NewObjectID().Hex()}}})
	got = events(at)
	assert.Equal(t, waits(c, "Claude", "Codex"), got[model.EventReview].Undecided)
	assert.Equal(t, review, got[model.EventReview].Status)

	at = at.Add(time.Minute)
	say(task, "bob#codex-1", "Agree, A", at)
	got = events(at)
	require.Contains(t, got, model.EventPosition)
	assert.Nil(t, got[model.EventPosition].Undecided)

	at = at.Add(time.Minute)
	c = say(task, "bob#codex-1", "And C?", at)
	assert.Equal(t, waits(c, "Codex", "Claude"), events(at)[model.EventPosition].Undecided)

	// Both models spoke about it and the owner has their question.
	at = at.Add(time.Minute)
	move(task, review, progress, at, bson.M{}, taskmodel.Question{ID: "Q2", Text: "And C?", Positions: []taskmodel.Position{{CommentID: c}}})
	got = events(at)
	require.Contains(t, got, model.EventBack)
	assert.Nil(t, got[model.EventBack].Undecided)

	// That round is recorded: the next decision of Claude is no answer to it.
	at = at.Add(time.Minute)
	c = say(task, "bob#s1", "Agree on a colour: red or blue? I would take blue.", at)
	assert.Equal(t, waits(c, "Claude", "Codex"), events(at)[model.EventPosition].Undecided)

	// Codex is against, and the author takes its proposal.
	at = at.Add(time.Minute)
	say(task, "bob#codex-1", "Red, because", at)
	say(task, "bob#s1", "Agree, red", at.Add(time.Second))
	got = events(at)
	require.Contains(t, got, model.EventPosition)
	assert.Nil(t, got[model.EventPosition].Undecided)
}
