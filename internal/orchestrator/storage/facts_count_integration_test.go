//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// today reads the cost of the day of these runs of the orchestrator and its reviews.
func (m *money) today(ids ...bson.ObjectID) *model.Day {
	m.t.Helper()
	day := utc.Now().Truncate(24 * time.Hour)
	runs := make([]model.Run, len(ids))
	for i, id := range ids {
		runs[i] = model.Run{RunID: id, Role: model.RoleExecutor, ProjectID: m.project}
	}
	reviews, err := m.facts.Reviews(m.ctx, m.project, day)
	require.NoError(m.t, err)
	got, err := m.facts.Day(m.ctx, m.project, runs, reviews, day, utc.Now())
	require.NoError(m.t, err)
	return got
}

// Only what was spent today by runs of this tenant counts, also by one that is open
// for days.
func TestDay_OfTodayAndThisTenant(t *testing.T) {
	m := newMoney(t)
	now := utc.Now()
	before := m.run(100, now.Add(-24*time.Hour), false, nil)
	after := m.run(100, now.Add(24*time.Hour), false, nil)
	bob := m.run(100, now, false, bson.M{"tenantID": m.tenant + "-bob"})
	open := m.run(1, now, true, bson.M{"createdAt": now.Add(-9 * 24 * time.Hour)})
	two := m.run(2, now, false, nil)
	got := m.today(before, after, bob, open, two)
	assert.InDelta(t, 3, got.Work.USD, 1e-9)
	assert.Equal(t, []bson.ObjectID{open}, got.Live)
}

// A run with steps costs what its steps did, and one nobody wrote to today is still live.
func TestDay_StepsAndQuietRuns(t *testing.T) {
	m := newMoney(t)
	now, old := utc.Now(), utc.Now().Add(-48*time.Hour)
	var ids []bson.ObjectID
	for _, doc := range []bson.M{
		{"live": false, "updatedAt": now, "steps": []bson.M{{"name": "agent", "status": "ok", "startedAt": now, "endedAt": now, "costUSD": 1.5}}},
		{"live": true, "updatedAt": old},
	} {
		id := bson.NewObjectID()
		doc["_id"], doc["tenantID"], doc["createdAt"] = id, m.tenant, old
		doc["taskID"] = bson.NewObjectID() // one live run for each task, whatever the tenant
		_, err := m.ses.Collection("agent_runs").InsertOne(m.ctx, doc)
		require.NoError(t, err)
		ids = append(ids, id)
	}
	got := m.today(ids...)
	assert.InDelta(t, 1.5, got.Work.USD, 1e-9)
	assert.Equal(t, ids[1:], got.Live)
}

// What a hosted Codex review reports is on the day, and a part without a price is told.
func TestDay_AHostedReviewWithAPartWithoutAPrice(t *testing.T) {
	m := newMoney(t)
	for name, c := range map[string]struct {
		usd      float64
		partial  bool
		unpriced int
	}{
		"a priced model":          {2, false, 0},
		"a part without a price":  {2, true, 1},
		"a model without a price": {0, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			m.project = bson.NewObjectID()
			now := utc.Now()
			m.run(c.usd, now, false, bson.M{
				"reviewTasks": []string{"DEMO-3"}, "reviewCommit": bson.M{"projectID": m.project},
				"hosted": bson.M{"costUSD": c.usd, "costAt": now, "costWhole": !c.partial, "costHours": []bson.M{{"hour": now, "usd": c.usd}},
					"usage": []runnermodel.StepModel{{Model: "codex-auto-review", In: 9, USD: c.usd}}},
			})
			got := m.today()
			assert.InDelta(t, c.usd, got.Reviews.USD, 1e-9)
			assert.Equal(t, c.unpriced, got.Reviews.UnpricedRuns)
		})
	}
}
