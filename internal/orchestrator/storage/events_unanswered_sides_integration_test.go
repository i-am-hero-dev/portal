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

// toldBetween are the comments told as unanswered in the window, each with its end.
func (r *handRig) toldBetween(since, until time.Time) map[string]time.Time {
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Since: since, Until: until})
	require.NoError(r.t, err)
	out := map[string]time.Time{}
	for _, e := range events {
		if e.Kind == model.EventUnanswered {
			assert.NotContains(r.t, out, e.Detail, "told twice")
			out[e.Detail] = e.At
		}
	}
	return out
}

func TestUnanswered_AdjacentWindows(t *testing.T) {
	r := newHand(t)
	cut := r.now.Truncate(time.Millisecond)
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, nil)
	early := r.decides(k, "claude#1", cut.Add(-time.Hour), "A or B?")
	again := r.decides(k, "claude#1", cut.Add(-time.Hour), "C or D?")
	late := r.decides(k, "claude#1", cut.Add(-time.Hour), "E or F?")
	r.round(k, early, runnermodel.RunCleaned, cut.Add(-time.Second))
	r.round(k, again, runnermodel.RunCleaned, cut.Add(-time.Second))
	r.round(k, again, runnermodel.RunCleaned, cut.Add(time.Second))
	r.round(k, late, runnermodel.RunCleaned, cut)
	first, second := r.toldBetween(cut.Add(-time.Minute), cut), r.toldBetween(cut, cut.Add(time.Minute))
	assert.Len(t, first, 1)
	assert.Contains(t, first, early.Hex())
	assert.Len(t, second, 2)
	assert.Contains(t, second, again.Hex())
	assert.Contains(t, second, late.Hex())
}

func TestUnanswered_ThePromptChangesSides(t *testing.T) {
	r := newHand(t)
	prompt := bson.NewObjectID()
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.PromptHolds = map[string]string{prompt.Hex(): taskmodel.ModelCodex}
	})
	r.insert("task_comments", bson.M{"_id": prompt, "tenantID": r.tenant, "taskID": k.ID, "type": taskmodel.CommentDecision, "authorType": "agent",
		"authorID": taskmodel.ReviewLimitAuthor, "body": "How to go on?", "createdAt": r.now.Add(-time.Minute)})
	r.round(k, prompt, runnermodel.RunCleaned, r.now)
	ev, ok := r.unanswered(k)
	assert.True(t, ok)
	assert.True(t, ev.OfClaude)
}

func TestUnanswered_AReviewSettlesThePrompt(t *testing.T) {
	r := newHand(t)
	prompt, review := bson.NewObjectID(), bson.NewObjectID()
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.PromptHolds = map[string]string{prompt.Hex(): taskmodel.ModelClaude}
		k.Questions = []taskmodel.Question{{ID: "Q1", Answer: "Cut it in two", AnsweredAt: &r.now, AnsweredWith: taskmodel.AnswerAgreed,
			Positions: []taskmodel.Position{{CommentID: prompt.Hex()}, {CommentID: review.Hex()}}}}
	})
	at := r.now.Add(-time.Minute)
	r.insert("task_comments", bson.M{"_id": prompt, "tenantID": r.tenant, "taskID": k.ID, "type": taskmodel.CommentDecision, "authorType": "agent",
		"authorID": taskmodel.ReviewLimitAuthor, "body": "How to go on?", "createdAt": at})
	r.insert("task_comments", bson.M{"_id": review, "tenantID": r.tenant, "taskID": k.ID, "type": taskmodel.CommentReview, "authorType": "agent",
		"authorID": "t#codex-1", "body": "Agree, cut it in two.", "createdAt": at.Add(time.Second)})
	r.round(k, prompt, runnermodel.RunCleaned, r.now)
	_, ok := r.unanswered(k)
	assert.False(t, ok, "Between")
	assert.NotEqual(t, model.EventUnanswered, r.stuckAt(r.now.Add(time.Hour), "DEMO-1")["DEMO-2"].Kind, "Stuck")
}

func TestUnanswered_ADeletedCommentOfAQuestionInTriage(t *testing.T) {
	r := newHand(t)
	gone := bson.NewObjectID()
	k := r.stuckPut("DEMO-2", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.Questions = []taskmodel.Question{{ID: "Q1", Triage: &taskmodel.QuestionTriage{State: taskmodel.TriagePending}, Positions: []taskmodel.Position{{CommentID: gone.Hex()}}}}
	})
	r.round(k, gone, runnermodel.RunCleaned, r.now)
	_, ok := r.unanswered(k)
	assert.False(t, ok)
}
