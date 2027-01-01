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

// The first run knew that somebody had the back or that it waited. It becomes free after
// that run, and no session can take it: one run is told, once.
func TestWake_ABackThatBecameFree(t *testing.T) {
	decision := func(r *freedRig, k *taskmodel.Task, by, name string) {
		r.comment(k, &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: r.at(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: by, AuthorName: name, Body: "Two ways: A or B. I recommend A."})
	}
	for name, tc := range map[string]struct {
		before, after func(r *freedRig, k *taskmodel.Task)
	}{
		"its author gives it away": {
			before: func(r *freedRig, k *taskmodel.Task) { r.give(k, "author") },
			after:  func(r *freedRig, k *taskmodel.Task) { r.refuses(k, "author") },
		},
		"its author stays away": {
			before: func(*freedRig, *taskmodel.Task) {},
			after:  func(r *freedRig, _ *taskmodel.Task) { r.skip += 20 * time.Minute },
		},
		"its author stopped": {
			before: func(r *freedRig, k *taskmodel.Task) {
				r.change(k, bson.M{"claim": taskmodel.Claim{ActorID: "tok#author", ActorType: "agent", ClaimedAt: r.at(), ExpiresAt: r.at().Add(5 * time.Hour)}})
			},
			after: func(r *freedRig, k *taskmodel.Task) {
				r.drop(k)
				r.change(k, bson.M{"claimLog": bson.A{taskmodel.ClaimEvent{Action: taskmodel.ClaimActionReleased, At: r.at()}}})
				r.session("author", bson.M{"closed": true})
			},
		},
		"its decision is settled": {
			before: func(r *freedRig, k *taskmodel.Task) {
				r.session("author", bson.M{"closed": true})
				decision(r, k, "tok", "Claude")
			},
			after: func(r *freedRig, k *taskmodel.Task) { decision(r, k, "tok#codex-1", "Codex") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t, "author")
			r.open("author", nil)
			k := r.back("DEMO-81", "author")
			tc.before(r, k)
			r.skip += freedLater
			events := r.look()
			require.NotNil(t, freedFind(events, model.EventVerdict, "DEMO-81"))
			assert.Zero(t, canStart(events, "DEMO-81"))

			tc.after(r, k)
			r.skip += 2 * freedLater
			assert.Equal(t, 1, canStart(r.lost(), "DEMO-81"))
			assert.Equal(t, 1, r.next("DEMO-82"), "that run was lost")
			assert.Zero(t, r.next("DEMO-83"), "a run was told")
		})
	}
}

// It becomes free, and another session takes it.
func TestWake_ABackThatBecameFreeAndWasTaken(t *testing.T) {
	r := newFreed(t, "author", "two")
	r.open("author", nil)
	k := r.back("DEMO-81", "author")
	r.give(k, "author")
	r.skip += freedLater
	r.look()
	r.open("two", nil)
	r.refuses(k, "author")
	r.give(k, "two")
	r.skip += freedLater
	assert.Zero(t, r.next("DEMO-82"))
}

// Nobody was there, then a session had it and gave it away: that is news again.
func TestWake_ABackThatBecameFreeTwice(t *testing.T) {
	r := newFreed(t, "one")
	k := r.back("DEMO-81", "")
	r.skip += freedLater
	require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	r.open("one", nil)
	r.give(k, "one")
	assert.Zero(t, r.next("DEMO-82"))
	r.refuses(k, "one")
	r.session("one", bson.M{"closed": true})
	r.skip += freedLater
	assert.Equal(t, 1, r.next("DEMO-83"))
	assert.Zero(t, r.next("DEMO-84"))
}

// A run that somebody starts by hand names no event, so it takes none away.
func TestWake_ABackThatBecameFreeBeforeARunByHand(t *testing.T) {
	r := newFreed(t, "author")
	r.open("author", nil)
	k := r.back("DEMO-81", "author")
	r.give(k, "author")
	r.skip += freedLater
	r.look()
	r.refuses(k, "author")
	r.ran(nil, r.at(), "cleaned")
	r.since = r.at()
	r.skip += freedLater
	assert.Equal(t, 1, r.next("DEMO-82"))
	assert.Zero(t, r.next("DEMO-83"))
}

// Its author is at other work, as one that waits for a usage limit is: one run is told that
// anybody may get it, once.
func TestWake_ABackWhoseAuthorWaitsForALimit(t *testing.T) {
	r := newFreed(t, "author")
	k := r.back("DEMO-81", "author")
	r.open("author", bson.M{"taskID": bson.NewObjectID(), "endedAt": nil})
	r.skip += freedLater
	require.Equal(t, 1, canStart(r.look(), k.Key))
	r.skip += 20 * time.Minute
	assert.Zero(t, r.next("DEMO-83"))
}
