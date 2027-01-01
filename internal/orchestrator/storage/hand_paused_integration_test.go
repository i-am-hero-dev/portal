//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"

	taskmodel "iamhero.dev/internal/task/model"
)

// gaveBack stores a task that the session gave back at that time.
func (r *handRig) gaveBack(key, session string, at time.Time, work bool) {
	r.put(key, taskmodel.StatusTodo, taskmodel.PriorityMedium, func(k *taskmodel.Task) {
		k.Refusals = []taskmodel.Refusal{{SessionID: session, At: at}}
		if work {
			k.WorkRefusals = []taskmodel.WorkRefusal{{SessionID: session, At: at}}
		}
	})
}

func (r *handRig) paused(after time.Duration) []string {
	r.t.Helper()
	out, err := r.events.Paused(r.ctx, []string{"one", "two"}, r.now.Add(after))
	require.NoError(r.t, err)
	return out
}

func TestPaused_OneRefusalPausesTwoEndIt(t *testing.T) {
	r := newHand(t)
	r.gaveBack("DEMO-1", "one", r.now, true)
	r.gaveBack("DEMO-2", "two", r.now, false) // a back, or an assignment of a person or a run
	assert.Equal(t, []string{"one"}, r.paused(29*time.Minute))
	assert.Empty(t, r.paused(31*time.Minute))
	r.gaveBack("DEMO-3", "one", r.now.Add(8*time.Minute), true)
	assert.Equal(t, []string{"one"}, r.paused(24*time.Hour))
}

func TestPaused_AskingOrClaimingCountsAnew(t *testing.T) {
	for name, wants := range map[string]func(r *handRig, at time.Time){
		"asked": func(r *handRig, at time.Time) {
			r.insert("orchestrator_asks", bson.M{"tenantID": r.tenant, "sessionID": "one", "projectID": r.project, "slots": 1, "at": at})
		},
		"claimed": func(r *handRig, at time.Time) {
			r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "one"})
			r.put("DEMO-9", taskmodel.StatusInProgress, taskmodel.PriorityLow, func(k *taskmodel.Task) {
				k.ClaimStarts = []taskmodel.ClaimStart{{ByID: "token#one", At: at}}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.gaveBack("DEMO-1", "one", r.now, true)
			r.gaveBack("DEMO-2", "one", r.now.Add(time.Minute), true)
			wants(r, r.now.Add(2*time.Minute))
			assert.Empty(t, r.paused(3*time.Minute))
			r.gaveBack("DEMO-3", "one", r.now.Add(4*time.Minute), true)
			assert.Equal(t, []string{"one"}, r.paused(5*time.Minute), "one since then")
			assert.Empty(t, r.paused(35*time.Minute))
		})
	}
}

// An ask is removed after a week. What was refused before it does not count again then.
func TestPaused_AnAskThatExpiredStillCounts(t *testing.T) {
	r := newHand(t)
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "one"})
	r.gaveBack("DEMO-1", "one", r.now, true)
	r.gaveBack("DEMO-2", "one", r.now.Add(time.Minute), true)
	asks := storage.NewAsks(r.ses)
	require.NoError(t, asks.EnsureIndexes(r.ctx)) // one ask per session, as in production
	newer := &model.Ask{ProjectID: r.project, SessionID: "one", Slots: 1, At: r.now.Add(2 * time.Minute)}
	_, err := asks.Put(r.ctx, nil, newer)
	require.NoError(t, err)
	// An older one whose write comes later does not set the time back, before both refusals.
	_, err = asks.Put(r.ctx, nil, &model.Ask{ProjectID: r.project, SessionID: "one", Slots: 1, At: r.now.Add(-time.Minute)})
	require.NoError(t, err)
	r.expireAsks("one", 1)
	assert.Empty(t, r.paused(8*24*time.Hour))
}
