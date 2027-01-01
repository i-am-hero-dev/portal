//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestAtWork(t *testing.T) {
	session := func(r *handRig, set bson.M) {
		_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "one"}, bson.M{"$set": set})
		require.NoError(r.t, err)
	}
	bound := func(status string) func(*handRig, *taskmodel.Task) {
		return func(r *handRig, _ *taskmodel.Task) { session(r, bson.M{"taskID": r.todo("DEMO-3", status).ID}) }
	}
	claims := func(status string) func(*handRig, *taskmodel.Task) {
		return func(r *handRig, _ *taskmodel.Task) {
			r.put("DEMO-3", status, "", func(o *taskmodel.Task) {
				o.Claim = &taskmodel.Claim{ActorID: "tok#one", ClaimedAt: r.now.Add(-time.Minute), ExpiresAt: r.now.Add(time.Hour)}
			})
		}
	}
	for name, c := range map[string]struct {
		set  func(r *handRig, handed *taskmodel.Task)
		want bool
	}{
		"nothing else":             {func(*handRig, *taskmodel.Task) {}, false},
		"bound to one in progress": {bound(taskmodel.StatusInProgress), true},
		"bound to a done one":      {bound(taskmodel.StatusDone), false},
		"bound to one on hold":     {bound(taskmodel.StatusHold), false},
		"bound to one in review":   {bound(taskmodel.StatusReview), false},
		"bound to the handed one":  {func(r *handRig, k *taskmodel.Task) { session(r, bson.M{"taskID": k.ID}) }, false},
		"a claim, not bound":       {claims(taskmodel.StatusInProgress), true},
		"a claim on a done one":    {claims(taskmodel.StatusDone), false},
		"reviews": {func(r *handRig, _ *taskmodel.Task) {
			r.put("DEMO-3", taskmodel.StatusReview, "", func(o *taskmodel.Task) {
				o.ReviewHold = &taskmodel.ReviewHold{SessionID: "one", StartedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}
			})
		}, true},
		"closed": {func(r *handRig, k *taskmodel.Task) {
			bound(taskmodel.StatusInProgress)(r, k)
			session(r, bson.M{"closed": true})
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.open("one", nil)
			k := r.put("DEMO-81", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) { k.Assignment = r.given("one", r.now.Add(time.Hour)) })
			c.set(r, k)
			got, err := storage.NewFacts(r.ses).AtWork(r.ctx, []string{"one", "unknown"}, []bson.ObjectID{k.ID}, r.now)
			require.NoError(t, err)
			assert.Equal(t, c.want, got["one"])
			assert.False(t, got["unknown"])
		})
	}
}
