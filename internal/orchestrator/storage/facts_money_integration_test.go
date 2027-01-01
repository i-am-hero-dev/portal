//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	scanmodel "iamhero.dev/internal/secscan/model"
	scanstore "iamhero.dev/internal/secscan/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type money struct {
	t       *testing.T
	ctx     context.Context
	ses     *mg.Session
	facts   *storage.Facts
	project bson.ObjectID
	tenant  string
	noon    time.Time
}

func newMoney(t *testing.T) *money {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	return &money{
		t: t, ctx: tenant.Set(context.Background(), owner), tenant: owner, ses: ses, facts: storage.NewFacts(ses), project: bson.NewObjectID(),
		noon: utc.Now().Truncate(24 * time.Hour).Add(12 * time.Hour),
	}
}

// run stores a run that cost usd at a moment; more says what kind it is.
func (m *money) run(usd float64, at time.Time, live bool, more bson.M) bson.ObjectID {
	id := bson.NewObjectID()
	doc := bson.M{
		"_id": id, "tenantID": m.tenant, "taskID": bson.NewObjectID(), "live": live, "createdAt": at, "updatedAt": utc.Now(), "sessionHigh": 3,
		"hosted": bson.M{"costUSD": usd, "costAt": at, "costHours": []bson.M{{"hour": at, "usd": usd}}},
	}
	for k, v := range more {
		doc[k] = v
	}
	_, err := m.ses.Collection("agent_runs").InsertOne(m.ctx, doc)
	require.NoError(m.t, err)
	return id
}

// The cost of the day is what was spent in it, told apart by the orchestrator's work
// and the reviews; what was spent of late is told apart as well.
func TestDay_WorkReviewsAndWhatIsRecent(t *testing.T) {
	m := newMoney(t)
	day := m.noon.Truncate(24 * time.Hour)
	orchestrator := m.run(10, m.noon.Add(-8*time.Hour), false, nil)
	executor := m.run(6, m.noon.Add(-time.Hour), true, nil)
	yesterday := m.run(50, m.noon.AddDate(0, 0, -1), false, nil)
	own := []model.Run{
		{RunID: orchestrator, Role: model.RoleOrchestrator, Turn: model.Turn{Rules: "r"}},
		{RunID: executor, Role: model.RoleExecutor}, {RunID: yesterday, Role: model.RoleExecutor},
	}
	m.run(7.9, m.noon.Add(-7*time.Hour), false, bson.M{"reviewTasks": []string{"DEMO-7"}, "reviewCommit": bson.M{"projectID": m.project}})
	reviews, err := m.facts.Reviews(m.ctx, m.project, day)
	require.NoError(t, err)
	got, err := m.facts.Day(m.ctx, m.project, own, reviews, day, m.noon.Add(-2*time.Hour))
	require.NoError(t, err)
	assert.InDelta(t, 16, got.Work.USD, 1e-9)
	assert.InDelta(t, 6, got.Work.Recent, 1e-9)
	assert.InDelta(t, 7.9, got.Reviews.USD, 1e-9)
	assert.InDelta(t, 10, got.Own.USD, 1e-9, "the session that stays")
	assert.Equal(t, []bson.ObjectID{executor}, got.Live)
}

// A review names its project, so it counts whoever did the work of its task.
func TestReviews_CountWithoutAnExecutor(t *testing.T) {
	m := newMoney(t)
	day := m.noon.Truncate(24 * time.Hour)
	spent := func() float64 {
		reviews, err := m.facts.Reviews(m.ctx, m.project, day)
		require.NoError(t, err)
		got, err := m.facts.Day(m.ctx, m.project, nil, reviews, day, m.noon)
		require.NoError(t, err)
		return got.Reviews.USD
	}
	check := m.run(7, m.noon, false, bson.M{"review": bson.M{"kind": "check"}, "reviewOf": m.project})
	m.run(7, m.noon, false, bson.M{"reviewTasks": []string{"DEMO-9"}, "reviewOf": m.project})
	other := m.run(7, m.noon, false, bson.M{"review": bson.M{"kind": "check"}, "reviewOf": bson.NewObjectID()})
	worked := m.run(3, m.noon, false, nil)
	assert.InDelta(t, 14, spent(), 1e-9, "not that of another project, and no run that is no review")

	of, ours, err := m.facts.ReviewPaidBy(m.ctx, check)
	require.NoError(t, err)
	assert.True(t, ours)
	assert.Equal(t, m.project, of)
	of, ours, err = m.facts.ReviewPaidBy(m.ctx, other)
	require.NoError(t, err)
	assert.True(t, ours)
	assert.NotEqual(t, m.project, of)
	_, ours, err = m.facts.ReviewPaidBy(m.ctx, worked)
	require.NoError(t, err)
	assert.False(t, ours)
}

// What a model of the security scan costs counts as a review of the project on its day.
func TestDay_TheSecurityScanCountsAsReviews(t *testing.T) {
	m := newMoney(t)
	day := m.noon.Truncate(24 * time.Hour)
	paid := func(project bson.ObjectID, usd float64, at time.Time) {
		require.NoError(t, scanstore.New(m.ses).Answered(m.ctx, project, "acme/shop", strings.Repeat("a", 40), &scanmodel.Answer{Call: scanmodel.Call{At: at, Model: "claude-opus-5-6", USD: usd}}))
	}
	paid(m.project, 50, m.noon.AddDate(0, 0, -1))
	paid(bson.NewObjectID(), 50, m.noon)
	paid(m.project, 12, m.noon)
	got, err := m.facts.Day(m.ctx, m.project, nil, nil, day, m.noon)
	require.NoError(t, err)
	assert.InDelta(t, 12, got.Reviews.USD, 1e-9)
	assert.InDelta(t, 12, got.Reviews.Recent, 1e-9)
	assert.Zero(t, got.Work.USD, "it does not count against the other limit")
}
