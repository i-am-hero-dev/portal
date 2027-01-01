//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
)

// Two open pull requests: one head with its tests passed is enough to start a review.
func TestMongo_NotOverPerAwaitingHead(t *testing.T) {
	r, task, rn := setupRails(t), inReview(), machine("alice")
	r.named = true
	n, err := r.trains.Ask(r.ctx, "acme", task.ID, "")
	require.NoError(t, err)
	turn, err := r.plan.Begin(r.ctx, "acme", task.ID)
	require.NoError(t, err)
	_, err = r.plan.Plan(r.ctx, &testtrain.Asked{
		TenantID: "acme", TaskID: task.ID, Turn: turn, Person: "alice", HandOver: bson.NewObjectID(),
		Heads: []testtrain.Head{{Repo: "acme/shop", SHA: first, Commits: []string{first}}, {Repo: "acme/shop", SHA: second, PR: 2, Commits: []string{second}}},
	})
	require.NoError(t, err)
	require.NoError(t, r.plan.Settle(r.ctx, "acme", task.ID, n, turn))
	waits := func(awaiting ...string) bool {
		got, err := r.board.NotOver(r.ctx, task, awaiting)
		require.NoError(t, err)
		return got
	}
	assert.True(t, waits(first, second), "both wait")
	for j := r.take(t, rn); j != nil; j = r.take(t, rn) {
		if j.SHA == first {
			r.pass(t, rn, j)
		}
	}
	assert.False(t, waits(first, second), "the first can be reviewed")
	assert.True(t, waits(second), "the first has its ok, the second still runs")
	assert.True(t, waits(), "no open pull request: every commit counts")
}
