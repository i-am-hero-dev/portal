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

// A run was told of it, a session had it since and gives it away a second before a look.
func TestBetween_ABackGivenAwayRightBeforeALook(t *testing.T) {
	r := newHand(t)
	k, _ := r.back("DEMO-81", "")
	got := r.freed(r.now)
	require.Len(t, got, 1)
	r.toldOf(got[0], true)
	given := r.given("author", r.now.Add(time.Hour))
	given.AssignedAt = r.now.Add(time.Minute)
	r.change(k, bson.M{"assignment": given})
	require.Empty(t, r.freed(r.now.Add(2*time.Minute)))

	r.change(k, bson.M{"assignment": nil, "refusals": []taskmodel.Refusal{{SessionID: "author", At: r.now.Add(3 * time.Minute), AssignedAt: given.AssignedAt}}})
	got = r.freed(r.now.Add(3*time.Minute - time.Second))
	require.Len(t, got, 1)
	r.toldOf(got[0], true)
	assert.Empty(t, r.freed(r.now.Add(10*time.Minute)))
}

// A session gets the back after a run was told of it, and lets go in each of the ways there
// are: one run is told again. What is only written down later is no new time without a holder.
func TestBetween_ABackToldAgainAfterEachHolder(t *testing.T) {
	const later = 65 * time.Second
	claim := func(r *handRig, k *taskmodel.Task, until time.Time) {
		r.change(k, bson.M{
			"claim":       taskmodel.Claim{ActorID: "tok#x", ActorType: "agent", ClaimedAt: r.now, ExpiresAt: until},
			"claimStarts": bson.A{taskmodel.ClaimStart{ByID: "tok#x", At: r.now}},
		})
	}
	released := func(r *handRig, k *taskmodel.Task, at time.Time) {
		r.change(k, bson.M{"claim": nil, "claimLog": bson.A{taskmodel.ClaimEvent{Action: taskmodel.ClaimActionReleased, At: at}}})
	}
	nothing := func(*handRig, *taskmodel.Task, time.Time) {}
	end := func(r *handRig) time.Time { return r.now.Add(2 * later) }
	for name, tc := range map[string]struct {
		takes      func(r *handRig, k *taskmodel.Task)
		ends, late func(r *handRig, k *taskmodel.Task, at time.Time)
	}{
		"released": {
			takes: func(r *handRig, k *taskmodel.Task) { claim(r, k, r.now.Add(time.Hour)) }, ends: released, late: nothing,
		},
		"its claim ran out, and it releases it later": {
			takes: func(r *handRig, k *taskmodel.Task) { claim(r, k, end(r)) }, ends: nothing, late: released,
		},
		"its assignment ran out, and it refuses it later": {
			takes: func(r *handRig, k *taskmodel.Task) {
				r.change(k, bson.M{"assignment": taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "x", AssignedAt: r.now, ExpiresAt: end(r)}})
			},
			ends: nothing,
			late: func(r *handRig, k *taskmodel.Task, at time.Time) {
				r.change(k, bson.M{"assignment": nil, "refusals": []taskmodel.Refusal{{SessionID: "x", At: at, AssignedAt: r.now}}})
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k, _ := r.back("DEMO-81", "")
			got := r.freed(r.now)
			require.Len(t, got, 1)
			r.toldOf(got[0], true)
			tc.takes(r, k)
			assert.Empty(t, r.freed(r.now.Add(later)))
			tc.ends(r, k, end(r))
			got = r.freed(end(r).Add(later))
			require.Len(t, got, 1)
			r.toldOf(got[0], true)
			tc.late(r, k, end(r).Add(2*later))
			assert.Empty(t, r.freed(end(r).Add(3*later)))
		})
	}
}
