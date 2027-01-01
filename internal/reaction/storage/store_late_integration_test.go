//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// lateRun is a record of a new task whose asked session ran out of time, and what happens to it.
type lateRun struct {
	take                   func(comment ...bson.ObjectID) bool
	replace, comeBack, end func()
}

func askedLate(t *testing.T) lateRun {
	t.Helper()
	store, task, run := newStore(t), bson.NewObjectID(), bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	ask := func() *reaction.Record {
		r, _, err := store.Request(ctx, request(task, first, tasktier.ReviewCodex, tasktier.HoldsBoth))
		require.NoError(t, err)
		return r
	}
	r := ask()
	_, err := store.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, Session: "codex-a"})
	require.NoError(t, err)
	_, err = store.EndAttempt(ctx, r.ID, run, "no verdict") // what comes now is late
	require.NoError(t, err)
	one := bson.NewObjectID()
	return lateRun{
		take: func(comment ...bson.ObjectID) bool { // no comment: the first answer again
			ok, err := store.AnswerLate(ctx, r.ID, run, append(comment, one)[0])
			require.NoError(t, err)
			return ok
		},
		replace:  func() { require.NoError(t, store.Retire(ctx, task, r.Repo, []string{second})) },
		comeBack: func() { ask() },
		end: func() {
			_, err := store.Cancel(ctx, r.ID, run, "somebody ended its review")
			require.NoError(t, err)
		},
	}
}

// A replaced record takes no late answer, also when its commit comes back, nor does an ended
// review.
func TestAnswerLate_AfterAReplacement(t *testing.T) {
	l := askedLate(t)
	l.replace()
	assert.False(t, l.take())
	l.comeBack()
	assert.False(t, l.take(), "its run is among the earlier ones")

	l = askedLate(t)
	l.end()
	assert.False(t, l.take())
}

// The hub and the sweep both ask: the second one gets the same answer whatever came between.
func TestAnswerLate_TakenStaysTaken(t *testing.T) {
	l := askedLate(t)
	require.True(t, l.take())
	require.True(t, l.take())
	l.end()
	assert.True(t, l.take(), "an end that came after")
	l.replace()
	assert.True(t, l.take())
	l.comeBack()
	assert.True(t, l.take(), "also among the earlier ones")
}

// A second, different verdict of the run is an answer of its own.
func TestAnswerLate_AnotherVerdictOfTheRunIsNotTaken(t *testing.T) {
	l := askedLate(t)
	require.True(t, l.take())
	l.replace()
	assert.False(t, l.take(bson.NewObjectID()))
}
