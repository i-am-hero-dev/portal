package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// iamhero closes a merged task when the deploy has it. After a day without a marker, or when
// something else is missing, somebody has to look.
func TestWaitsOn_TheDeploy(t *testing.T) {
	now := utc.Now()
	merged := func(ago time.Duration) *deliverymodel.Delivery {
		return &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 1, State: deliverymodel.PRMerged, At: now.Add(-ago)}}}
	}
	for name, tc := range map[string]struct {
		rec      *deliverymodel.Delivery
		toDeploy bool
		tag      string
		waits    bool
	}{
		"just merged":             {merged(time.Hour), true, "", true},
		"a day without a marker":  {merged(deliverymodel.Unmarked + time.Minute), true, "", false},
		"a repo without deploys":  {merged(time.Hour), false, "", false},
		"a manual scenario waits": {merged(time.Hour), true, "manual", false},
		"another task checks it":  {merged(time.Hour), true, "checked", true},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusReview}
			var checked map[bson.ObjectID][]string
			if tc.tag != "" {
				tk.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual"}}
			}
			if tc.tag == "checked" {
				checked = map[bson.ObjectID][]string{tk.ID: {"S1"}}
			}
			b := &board{q: &orchestrator.StuckQuery{At: now}, merged: map[bson.ObjectID]*deliverymodel.Delivery{tk.ID: tc.rec}, toDeploy: map[bson.ObjectID]bool{tk.ID: tc.toDeploy}, checked: checked}
			assert.Equal(t, tc.waits, waitsOn(b, tk))
		})
	}
	failed := &taskmodel.Task{Scenarios: []taskmodel.Scenario{{ID: "S1", Tag: "manual"}}, LastAnswers: []taskmodel.ScenarioResult{{ID: "S1", Result: "fail"}}}
	assert.Equal(t, []string{"S1"}, openManual(failed, []string{"S1"}), "a check answers for nobody who tried it")
}
