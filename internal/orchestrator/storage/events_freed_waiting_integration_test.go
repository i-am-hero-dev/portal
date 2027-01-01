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

func TestWake_ABackThatWaitsIsNoStart(t *testing.T) {
	for name, set := range map[string]func(r *freedRig, k *taskmodel.Task) bson.M{
		"a question to the owner": func(*freedRig, *taskmodel.Task) bson.M {
			return bson.M{"questions": []taskmodel.Question{{ID: "Q1", Text: "which one?"}}}
		},
		"claimed": func(r *freedRig, _ *taskmodel.Task) bson.M {
			return bson.M{"claim": taskmodel.Claim{ActorID: "tok", ExpiresAt: r.at().Add(time.Hour)}}
		},
		"being reviewed": func(r *freedRig, _ *taskmodel.Task) bson.M {
			return bson.M{"reviewHold": taskmodel.ReviewHold{ID: bson.NewObjectID(), ExpiresAt: r.at().Add(time.Hour)}}
		},
		"behind another task": func(r *freedRig, _ *taskmodel.Task) bson.M {
			return bson.M{"dependsOn": []bson.ObjectID{r.put("DEMO-90", taskmodel.StatusSomeday, "", nil).ID}}
		},
		"a later date": func(r *freedRig, _ *taskmodel.Task) bson.M { return bson.M{"deferUntil": r.at().Add(24 * time.Hour)} },
		"on hold": func(*freedRig, *taskmodel.Task) bson.M {
			return bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress}
		},
		"a live run": func(r *freedRig, k *taskmodel.Task) bson.M {
			r.insert("agent_runs", bson.M{"tenantID": r.tenant, "taskID": k.ID, "state": "running", "live": true})
			return bson.M{"priority": taskmodel.PriorityLow}
		},
		"an open subtask": func(r *freedRig, k *taskmodel.Task) bson.M {
			r.put("DEMO-90", taskmodel.StatusHold, "", func(sub *taskmodel.Task) { sub.ParentTaskID = &k.ID })
			return bson.M{"priority": taskmodel.PriorityLow}
		},
		"its text is read": func(r *freedRig, _ *taskmodel.Task) bson.M {
			return bson.M{"reading": taskmodel.Reading{ID: bson.NewObjectID(), ExpiresAt: r.at().Add(time.Hour)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t, "one") // it is not open
			k := r.back("DEMO-81", "")
			r.change(k, set(r, k))
			r.review("DEMO-82")
			r.skip += freedLater
			events := r.look()
			assert.NotNil(t, freedFind(events, model.EventVerdict, "DEMO-81"))
			assert.Zero(t, canStart(events, "DEMO-81"))
		})
	}
}

// Somebody had the back and did not take it, all of it before a run was told: the run hears
// both, and the task counts for the queue.
func TestWake_ABackThatWasNotTaken(t *testing.T) {
	for name, tc := range map[string]struct {
		open, declined bool
	}{"ran out, nobody is there": {}, "ran out, all are busy": {open: true}, "declined, all are busy": {open: true, declined: true}} {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t, "one")
			if tc.open {
				r.open("one", bson.M{"taskID": bson.NewObjectID()})
			}
			k := r.back("DEMO-81", "")
			set := bson.M{"refusals": []taskmodel.Refusal{{SessionID: "one", At: r.at(), Declined: tc.declined}}}
			if !tc.declined {
				set["assignment"] = taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", AssignedAt: r.at().Add(-time.Minute), ExpiresAt: r.at()}
			}
			r.change(k, set)
			r.skip += freedLater
			events := r.look()
			assert.NotNil(t, freedFind(events, model.EventVerdict, "DEMO-81"))
			require.Equal(t, 1, canStart(events, "DEMO-81"))
			assert.False(t, freedFind(events, model.EventReady, "DEMO-81").FreeAfter.IsZero())
			untaken, declined := freedFind(events, model.EventUntaken, "DEMO-81"), freedFind(events, model.EventDeclined, "DEMO-81")
			assert.Equal(t, !tc.declined, untaken != nil)
			assert.Equal(t, tc.declined, declined != nil)
		})
	}
}
