//go:build integration

package storage_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// freedWait is a way in which a todo task can be started that waited: wait sets it up,
// and end ends it within 4 minutes.
type freedWait struct {
	wait, end func(r *freedRig, k *taskmodel.Task)
}

var freedWaits = map[string]freedWait{
	"its date comes": {
		wait: func(r *freedRig, k *taskmodel.Task) { r.change(k, bson.M{"deferUntil": r.at().Add(3 * time.Minute)}) },
		end:  func(*freedRig, *taskmodel.Task) {},
	},
	"its last dependency is closed": {
		wait: func(r *freedRig, k *taskmodel.Task) {
			r.change(k, bson.M{"dependsOn": []bson.ObjectID{r.put("DEMO-90", taskmodel.StatusInProgress, "", nil).ID}})
		},
		end: func(r *freedRig, k *taskmodel.Task) { r.closes(&taskmodel.Task{ID: r.task(k).DependsOn[0]}) },
	},
}

var freedHold = freedWait{
	wait: func(r *freedRig, k *taskmodel.Task) {
		r.change(k, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusTodo, "heldLog": bson.A{taskmodel.HeldChange{At: r.at()}}})
	},
	end: func(r *freedRig, k *taskmodel.Task) {
		r.change(k, bson.M{"status": taskmodel.StatusTodo, "heldLog": append(r.task(k).HeldLog, taskmodel.HeldChange{At: r.at(), Ended: true})})
	},
}

// freedNext starts a run for another reason and returns what it reads.
func (r *freedRig) freedNext(key string) []model.Event {
	r.t.Helper()
	r.review(key)
	r.skip += freedLater
	return r.look()
}

func freedOf(events []model.Event, key string) []model.Event {
	return slices.DeleteFunc(slices.Clone(events), func(e model.Event) bool { return e.TaskKey != key })
}

// The wait of a back ends while its decision is open: the run is asked for the answer and
// not told that the back can be started, whoever has it. That comes after the answer.
func TestWake_ABackWithADecisionWhenItsWaitEnds(t *testing.T) {
	ways := maps.Clone(freedWaits)
	ways["its hold ends"] = freedHold
	for name, tc := range ways {
		for who, assigned := range map[string]bool{"only its author may get it": false, "a session has it": true} {
			t.Run(name+", "+who, func(t *testing.T) {
				r := newFreed(t, "author")
				r.open("author", nil)
				k := r.back("DEMO-81", "author")
				r.change(k, bson.M{"status": taskmodel.StatusTodo})
				tc.wait(r, k)
				say := func(by, name, body string) {
					r.comment(k, &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: r.at(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: by, AuthorName: name, Body: body})
				}
				say("tok", "Claude", "Two ways: A or B. I recommend A.")
				if assigned {
					seen := r.at()
					r.change(k, bson.M{"assignment": taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "two", SeenAt: &seen, AssignedAt: seen, ExpiresAt: seen.Add(time.Hour)}})
				}
				r.skip += freedLater
				require.NotNil(t, freedFind(r.look(), model.EventVerdict, "DEMO-81"))
				tc.end(r, k)
				r.skip += 4 * time.Minute

				events := r.freedNext("DEMO-82")
				assert.Zero(t, canStart(events, "DEMO-81"))
				var asked []model.Event
				for _, e := range freedOf(events, "DEMO-81") {
					if e.Kind == model.EventPosition {
						asked = append(asked, e)
					}
				}
				require.Len(t, asked, 1, "%v", events)
				require.NotNil(t, asked[0].Undecided)
				assert.Equal(t, "Claude", asked[0].Undecided.By)
				assert.Empty(t, freedOf(r.freedNext("DEMO-83"), "DEMO-81"))
				if assigned {
					return
				}
				say("tok#codex-1", "Codex", "Agree, A")
				r.skip += 20 * time.Minute
				assert.Equal(t, 1, canStart(r.freedNext("DEMO-84"), "DEMO-81"))
				assert.Zero(t, canStart(r.freedNext("DEMO-85"), "DEMO-81"))
			})
		}
	}
}

// The wait of a back ends while somebody reads its text: it is told after that, once.
func TestWake_ABackThatIsReadWhenItsWaitEnds(t *testing.T) {
	for name, tc := range freedWaits {
		t.Run(name, func(t *testing.T) {
			r := newFreed(t)
			k := r.back("DEMO-81", "")
			r.change(k, bson.M{"status": taskmodel.StatusTodo, "reading": taskmodel.Reading{ID: bson.NewObjectID(), StartedAt: r.at(), ExpiresAt: r.at().Add(5 * time.Hour)}})
			tc.wait(r, k)
			r.skip += freedLater
			r.look()
			tc.end(r, k)
			r.skip += 4 * time.Minute
			assert.Zero(t, r.next("DEMO-82"))
			assert.Zero(t, r.next("DEMO-83"))
			r.change(k, bson.M{"reading.ended": "the reader stopped"})
			assert.Equal(t, 1, r.next("DEMO-84"))
			assert.Zero(t, r.next("DEMO-85"))
		})
	}
}
