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
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// decides stores a decision comment of k by an agent of a model.
func (r *handRig) decides(k *taskmodel.Task, author string, at time.Time, body string) bson.ObjectID {
	id := bson.NewObjectID()
	r.insert("task_comments", bson.M{"_id": id, "tenantID": r.tenant, "taskID": k.ID, "type": taskmodel.CommentDecision, "authorType": "agent",
		"authorID": author, "authorName": author, "body": body, "createdAt": at})
	return id
}

// round stores a hosted round for the comment: ended without an answer at a moment, or live.
func (r *handRig) round(k *taskmodel.Task, comment bson.ObjectID, state string, ended time.Time) {
	job := bson.M{"reviewID": comment, "projectID": r.project, "decision": comment}
	if !ended.IsZero() {
		job["noVerdict"], job["noVerdictAt"] = true, ended
	}
	r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "taskKey": k.Key, "state": state, "reviewCommit": job})
}

func (r *handRig) unanswered(k *taskmodel.Task) (model.Event, bool) {
	ev, ok := r.stuckEvents()[string(model.EventUnanswered)+" "+k.Key]
	return ev, ok
}

func TestUnanswered_TheSecondSilentRound(t *testing.T) {
	r := newHand(t)
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, nil)
	c := r.decides(k, "claude#1", r.now.Add(-time.Minute), "A or B?")
	r.round(k, c, runnermodel.RunCleaned, r.now.Add(-time.Second))
	ev, ok := r.unanswered(k)
	assert.True(t, ok)
	assert.Equal(t, c.Hex(), ev.Detail)
	assert.False(t, ev.Spent)
	r.round(k, c, runnermodel.RunCancelled, r.now)
	ev, _ = r.unanswered(k)
	assert.False(t, ev.Spent, "a cancelled round does not count to the cap")
	r.round(k, c, runnermodel.RunCleaned, r.now)
	ev, _ = r.unanswered(k)
	assert.True(t, ev.Spent)
	assert.NotContains(t, r.stuckEvents(), string(model.EventNoVerdict)+" DEMO-2", "no commit review was lost")
}

func TestUnanswered_NothingToSay(t *testing.T) {
	for name, after := range map[string]func(r *handRig, k *taskmodel.Task, c bson.ObjectID){
		"the other model answered": func(r *handRig, k *taskmodel.Task, _ bson.ObjectID) { r.decides(k, "codex-run-1", r.now, "Agree, A") },
		"a newer round is live": func(r *handRig, k *taskmodel.Task, c bson.ObjectID) {
			r.round(k, c, runnermodel.RunRunning, time.Time{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, nil)
			c := r.decides(k, "claude#1", r.now.Add(-time.Minute), "A or B?")
			r.round(k, c, runnermodel.RunCleaned, r.now.Add(-time.Second))
			after(r, k, c)
			_, ok := r.unanswered(k)
			assert.False(t, ok)
		})
	}
	r := newHand(t)
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, func(k *taskmodel.Task) {})
	gone := bson.NewObjectID()
	r.round(k, gone, runnermodel.RunCleaned, r.now)
	_, ok := r.unanswered(k)
	assert.False(t, ok, "the comment was deleted")
}

func TestUnanswered_TwoComments(t *testing.T) {
	r := newHand(t)
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, nil)
	first := r.decides(k, "claude#1", r.now.Add(-time.Minute), "A or B?")
	second := r.decides(k, "claude#1", r.now.Add(-time.Minute), "C or D?")
	r.round(k, first, runnermodel.RunCleaned, r.now)
	r.round(k, second, runnermodel.RunCleaned, r.now)
	events, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", Goal: "DEMO-1", At: r.now})
	require.NoError(t, err)
	var told []string
	for _, e := range events {
		if e.Kind == model.EventUnanswered {
			told = append(told, e.Detail)
		}
	}
	assert.ElementsMatch(t, []string{first.Hex(), second.Hex()}, told)
}

func TestUnanswered_ARoundAtALimit(t *testing.T) {
	r := newHand(t)
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, nil)
	c := r.decides(k, "claude#1", r.now.Add(-time.Minute), "A or B?")
	r.round(k, c, runnermodel.RunCleaned, r.now)
	r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "state": runnermodel.RunCleaned, "limit": bson.M{},
		"reviewCommit": bson.M{"reviewID": c, "projectID": r.project, "decision": c, "noVerdictAt": r.now}})
	ev, ok := r.unanswered(k)
	assert.True(t, ok)
	assert.False(t, ev.Spent, "a round that ended at a limit does not count to the cap")
}

// A recorded question ends the wait, and a prompt of iamhero waits for the model that did
// not put the hold.
func TestUnanswered_RecordedAndHeld(t *testing.T) {
	r := newHand(t)
	c := bson.NewObjectID()
	recorded := r.stuckPut("DEMO-3", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.Questions = []taskmodel.Question{{ID: "Q1", Positions: []taskmodel.Position{{CommentID: c.Hex()}}}}
	})
	r.insert("task_comments", bson.M{"_id": c, "tenantID": r.tenant, "taskID": recorded.ID, "type": taskmodel.CommentDecision, "authorType": "agent",
		"authorID": "claude#1", "body": "A or B?", "createdAt": r.now.Add(-time.Minute)})
	r.round(recorded, c, runnermodel.RunCleaned, r.now)
	_, ok := r.unanswered(recorded)
	assert.False(t, ok, "a question cites the comment")

	prompt := bson.NewObjectID()
	held := r.stuckPut("DEMO-4", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.PromptHolds = map[string]string{prompt.Hex(): taskmodel.ModelClaude}
	})
	r.insert("task_comments", bson.M{"_id": prompt, "tenantID": r.tenant, "taskID": held.ID, "type": taskmodel.CommentDecision, "authorType": "agent",
		"authorID": taskmodel.ReviewLimitAuthor, "body": "How to go on?", "createdAt": r.now.Add(-time.Minute)})
	r.decides(held, "claude#1", r.now.Add(-time.Second), "I would cut it in two.")
	r.round(held, prompt, runnermodel.RunCleaned, r.now)
	_, ok = r.unanswered(held)
	assert.True(t, ok, "the hold still waits for Codex")
}

func TestStuck_AnUnansweredDecision(t *testing.T) {
	r := newHand(t)
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, nil)
	c := r.decides(k, "claude#1", r.now.Add(-2*time.Hour), "A or B?")
	r.round(k, c, runnermodel.RunCleaned, r.now.Add(-time.Hour))
	got := r.stuckAt(r.now, "DEMO-1")["DEMO-2"]
	assert.Equal(t, model.EventUnanswered, got.Kind)
	assert.Equal(t, c.Hex(), got.Detail)
}
