//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// What keeps an unheld task in progress: the back of a review, also one that reopened a done
// task, or a conflict back. A move for a red check or a conflict after an ok is none.
func TestSentBack(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "one")
	stands := func(move taskmodel.StatusChange) bool {
		move.To, move.ChangedAt = taskmodel.StatusInProgress, r.now.Add(-time.Minute)
		r.change(k, bson.M{"statusHistory": []taskmodel.StatusChange{move}})
		got, err := r.events.SentBack(r.ctx, k)
		require.NoError(t, err)
		return got
	}

	assert.True(t, stands(taskmodel.StatusChange{From: taskmodel.StatusDone, SentBackAt: handSHA}), "the back of a review")
	_, err := r.ses.Collection("task_comments").DeleteMany(r.ctx, bson.M{"taskID": k.ID, "review": bson.M{"$ne": nil}})
	require.NoError(t, err)
	assert.False(t, stands(taskmodel.StatusChange{From: taskmodel.StatusReview, MovedFor: "red"}))
	assert.True(t, stands(taskmodel.StatusChange{From: taskmodel.StatusReview, ConflictBack: true}))
}
