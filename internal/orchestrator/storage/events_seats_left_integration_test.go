//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A session that is still bound to the task from before the review does not count as busy
// with other work.
func TestWake_ABackThatItsAuthorLeft(t *testing.T) {
	r := newHand(t)
	k := r.seatsHanded(11*time.Minute, func(k *taskmodel.Task) { k.Status = taskmodel.StatusInProgress })
	r.seatsSession(bson.M{"taskID": k.ID})
	r.written(k, "one", handSHA, r.now.Add(-3*time.Hour))
	r.says(k, taskmodel.ReviewBack, r.now.Add(-31*time.Minute))
	got, _ := r.seatsDeclined()
	if assert.Len(t, got, 1) {
		assert.Equal(t, "DEMO-2", got[0].TaskKey)
	}
}

// A declined task is an event while it needs somebody.
func TestWake_ADeclineThatNeedsNobody(t *testing.T) {
	declined := string(model.EventDeclined) + " DEMO-2"
	for name, set := range map[string]func(*handRig) bson.M{
		"": nil, // the control: it needs somebody
		"claimed and released": func(r *handRig) bson.M {
			return bson.M{"claimStarts": bson.A{taskmodel.ClaimStart{ByID: "bob", At: r.now.Add(time.Second)}}}
		},
		"assigned": func(r *handRig) bson.M {
			return bson.M{"assignment": taskmodel.Assignment{SessionID: "two", ExpiresAt: r.now.Add(time.Hour)}}
		},
		"claimed": func(r *handRig) bson.M {
			return bson.M{"claim": taskmodel.Claim{ActorID: "bob", ExpiresAt: r.now.Add(time.Hour)}}
		},
		"on hold": func(*handRig) bson.M { return bson.M{"status": taskmodel.StatusHold} },
		"asks": func(r *handRig) bson.M {
			return bson.M{"questions": bson.A{taskmodel.Question{ID: "Q1", AskedAt: r.now}}}
		},
		"blocked": func(r *handRig) bson.M {
			return bson.M{"dependsOn": bson.A{r.todo("DEMO-9", taskmodel.StatusInProgress).ID}}
		},
		"not declined": func(r *handRig) bson.M { // a refusal of its own, or from before the mark
			return bson.M{"refusals": bson.A{taskmodel.Refusal{SessionID: "one", At: r.now}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.put("DEMO-2", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
				k.Refusals = []taskmodel.Refusal{{SessionID: "one", At: r.now, Declined: true}}
			})
			if set != nil {
				r.change(k, set(r))
			}
			events := r.between(r.now.Add(-time.Minute), r.now.Add(time.Minute))
			if set == nil {
				assert.Contains(t, events, declined)
				return
			}
			assert.NotContains(t, events, declined)
		})
	}
}
