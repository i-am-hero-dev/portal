//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A merge that waits for its checks is nothing a session can do; any other reason is.
func TestCriticalOpen_RunningChecksStopNothing(t *testing.T) {
	const waits, holds, passed = deliverymodel.GateWaits, deliverymodel.GateHolds, deliverymodel.GatePassed
	type rows = map[string]string
	running := rows{deliverymodel.GatePull: passed, deliverymodel.GateCI: waits, deliverymodel.GateReviews: deliverymodel.GateUnseen}
	for name, c := range map[string]struct {
		sha    string
		cards  []rows // one pull request each, nil = no look yet
		age    time.Duration
		manual bool // the task also misses the answer to a manual scenario
		open   bool
	}{
		"the checks run":              {handSHA, []rows{running}, time.Hour, false, false},
		"no look yet":                 {handSHA, []rows{nil}, time.Hour, false, true},
		"a red check":                 {handSHA, []rows{{deliverymodel.GateCI: holds}}, time.Hour, false, true},
		"checks green":                {handSHA, []rows{{deliverymodel.GateCI: passed}}, time.Hour, false, true},
		"a conflict":                  {handSHA, []rows{{deliverymodel.GateCI: waits, deliverymodel.GatePull: holds}}, time.Hour, false, true},
		"a card of an old head":       {"0ld", []rows{running}, time.Hour, false, true},
		"an old card":                 {handSHA, []rows{running}, 3 * time.Hour, false, true},
		"a review is waited for":      {handSHA, []rows{{deliverymodel.GateCI: waits, deliverymodel.GateReviews: waits}}, time.Hour, false, true},
		"a tier review is waited for": {handSHA, []rows{{deliverymodel.GateCI: waits, deliverymodel.GateTierReviews: waits}}, time.Hour, false, true},
		"another thing is missing":    {handSHA, []rows{running}, time.Hour, true, true},
		"one of two does not run":     {handSHA, []rows{running, {deliverymodel.GateCI: passed}}, time.Hour, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			k := r.critical(taskmodel.StatusReview, nil)
			if c.manual {
				r.change(k, bson.M{"scenarios": bson.A{bson.M{"id": "S1", "tag": "manual", "text": "look"}}})
			}
			prs := bson.A{}
			for i, card := range c.cards {
				pr := bson.M{"repo": "acme/app", "number": 6 + i, "state": "open", "headSHA": handSHA, "at": r.now.Add(-time.Hour)}
				if card != nil {
					checks := bson.A{}
					for gate, state := range card {
						checks = append(checks, bson.M{"name": gate, "state": state})
					}
					pr["gate"] = bson.M{"sha": c.sha, "at": r.now.Add(-c.age), "checks": checks}
				}
				prs = append(prs, pr)
			}
			r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": k.Key, "prs": prs})
			r.says(k, taskmodel.ReviewOK, r.now.Add(-time.Hour))
			assert.Equal(t, c.open, r.criticalOpen())

			stuck, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: r.now})
			require.NoError(t, err)
			named := false
			for _, e := range stuck {
				named = named || e.TaskKey == k.Key && e.Kind == model.EventUnclosed
			}
			assert.True(t, named, "the heartbeat names it all the same")
		})
	}
}
