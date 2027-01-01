//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The open question for the owner's merge does not keep the conflict from being named and
// handed out.
func TestConflictBack_WithTheMergeQuestionOpen(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "one")
	r.change(k, bson.M{
		"statusHistory": []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ConflictBack: true, ChangedAt: r.now.Add(-time.Minute)}},
		"questions":     []taskmodel.Question{{ID: "Q1", Text: "Merge it?", SessionID: "one", AskedAt: r.now.Add(-time.Hour), MergePR: &taskmodel.PullRef{Repo: "acme/app", Number: 1}}},
	})
	_, err := r.ses.Collection("task_comments").DeleteMany(r.ctx, bson.M{"taskID": k.ID, "review": bson.M{"$ne": nil}})
	require.NoError(t, err)
	r.pullsStore(k, "conflict", map[int]string{1: "the PR conflicts with main"}, pullsPR(1, "open", r.now))

	var named []string
	for _, e := range r.pullsAll(r.now.Add(-time.Minute), r.now.Add(time.Minute)) {
		if e.Kind == model.EventConflict {
			named = append(named, e.TaskKey)
		}
	}
	assert.Equal(t, []string{"DEMO-81"}, named)
	assert.True(t, r.unheld("one", "two")["DEMO-81"].Conflict, "given to a session")
	r.open("one", nil)
	free, err := r.events.Free(r.ctx, []string{"one"}, r.now)
	require.NoError(t, err)
	assert.Equal(t, []string{"one"}, free, "the session that asked is not waiting for the owner")
}

// A conflict that its session ignores is declined, whatever merge question is open.
func TestConflictBack_DeclinedWithTheMergeQuestionOpen(t *testing.T) {
	r := newHand(t)
	r.seatsHanded(11*time.Minute, func(k *taskmodel.Task) {
		k.Status = taskmodel.StatusInProgress
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ConflictBack: true, ChangedAt: r.now.Add(-time.Hour)}}
		k.Questions = []taskmodel.Question{{ID: "Q1", AskedAt: r.now.Add(-2 * time.Hour), MergePR: &taskmodel.PullRef{Repo: "acme/app", Number: 1}}}
	})
	got, _ := r.seatsDeclined()
	require.Len(t, got, 1)
	assert.Equal(t, "DEMO-2", got[0].TaskKey)
}
