//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/service"
	"iamhero.dev/internal/spend/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// usageReader is the session part of a task's spend, straight from storage.
type usageReader struct{ s *eventstore.MongoStorage }

func (r usageReader) UsageForTasks(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]eventmodel.TaskUsage, error) {
	out := map[bson.ObjectID]eventmodel.TaskUsage{}
	for _, id := range ids {
		ivs, err := r.s.IntervalsForTask(ctx, id)
		if err != nil {
			return nil, err
		}
		var sessions []string
		for _, iv := range ivs {
			sessions = append(sessions, iv.SessionID)
		}
		use, err := r.s.UsageBySessions(ctx, sessions, eventmodel.RangeOf(ivs))
		if err != nil {
			return nil, err
		}
		out[id] = eventmodel.SumTaskUsage(use, ivs)
	}
	return out, nil
}

// CoverageForTasks is the same without the sums, like the transcript service.
func (r usageReader) CoverageForTasks(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]eventmodel.TaskUsage, error) {
	all, err := r.UsageForTasks(ctx, ids)
	for id, u := range all {
		all[id] = eventmodel.TaskUsage{Sessions: u.Sessions, Unknown: u.Unknown, Uploads: u.Uploads, Idle: u.Idle}
	}
	return all, err
}

// announced keeps what the roll-up said to open pages.
type announced struct{ list []string }

func (a *announced) SpendChanged(_ context.Context, tenantID string, project bson.ObjectID) {
	a.list = append(a.list, tenantID+" "+project.Hex())
}

// The rows of the roll-up add up to the spend of each task, however often it
// runs, after more work, and per tenant.
func TestRollup_MatchesTheTaskSpend(t *testing.T) {
	bg := context.Background()
	ses := dockermongo.OwnDatabase(t)
	events, runs, hours := eventstore.NewMongoStorage(ses), runnerstore.NewRunStorage(ses), storage.NewHourStorage(ses)
	require.NoError(t, events.EnsureIndexes(bg))
	require.NoError(t, runs.EnsureIndexes(bg))
	require.NoError(t, hours.EnsureIndexes(bg))

	var err error
	project, one, two, foreign := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for id, owner := range map[bson.ObjectID]string{one: "acme", two: "acme", foreign: "other"} {
		_, err = ses.Collection("tasks").InsertOne(bg, bson.M{"_id": id, "tenantID": owner, "projectID": project})
		require.NoError(t, err)
	}
	start := time.Date(2026, 12, 20, 22, 10, 0, 0, time.UTC)
	upload := func(tenantID, session string, answers int) {
		t.Helper()
		usage := make([]eventmodel.UsageEntry, 0, answers)
		for i := range answers {
			u := eventmodel.UsageEntry{At: start.Add(time.Duration(i) * 13 * time.Minute), Model: "claude-opus-5-6", Tokens: eventmodel.Tokens{In: 100, Out: int64(1000 + i)}}
			if i%4 == 3 {
				u.Model = "gpt-unknown"
			}
			usage = append(usage, u)
		}
		last := usage[len(usage)-1].At
		require.NoError(t, events.UpsertTranscript(tenant.Set(bg, tenantID), &eventmodel.Transcript{SessionID: session, StartedAt: start, LastAt: last,
			Usage: usage, UsageKnown: true, UsageThrough: &last, UpdatedAt: last}))
	}
	acme := tenant.Set(bg, "acme")
	bind := func(ctx context.Context, session string, task bson.ObjectID, at time.Time) {
		t.Helper()
		require.NoError(t, events.BindInterval(ctx, session, eventmodel.Binding{TaskID: task, TaskKey: "DEMO-1"}, at))
	}
	bind(acme, "s1", one, start)
	bind(acme, "s1", two, start.Add(2*time.Hour))
	bind(acme, "s2", one, start)
	bind(tenant.Set(bg, "other"), "s3", foreign, start)
	upload("acme", "s1", 30)
	upload("acme", "s2", 9)
	upload("other", "s3", 5)
	price := 3.5
	end := start.Add(26 * time.Hour)
	require.NoError(t, runs.Create(bg, &runnermodel.Run{TenantID: "acme", TaskID: two, TaskKey: "DEMO-2", State: runnermodel.RunCleaned, CreatedAt: start, UpdatedAt: end,
		Steps: []runnermodel.RunStep{{Name: "agent", Try: 1, Status: runnermodel.StepOK, StartedAt: start, EndedAt: &end, CostUSD: &price}}}))

	reader, err := service.New(runs, usageReader{events}, hours)
	require.NoError(t, err)
	pages := &announced{}
	rollup := service.NewRollup(hours, runs, events, pages, zap.NewNop())
	pass := func(r *service.Rollup) (sources int) {
		t.Helper()
		require.NoError(t, r.Run(bg, func() { sources++ }))
		return sources
	}
	bars := func(unit string, loc *time.Location) []model.TaskBar {
		t.Helper()
		out, berr := hours.Bars(acme, project, start.AddDate(0, 0, -2), start.AddDate(0, 0, 5), unit, loc)
		require.NoError(t, berr)
		return out
	}
	totals := service.NewTotals(runs, usageReader{events}, hours)
	check := func() {
		t.Helper()
		week, werr := totals.Totals(acme, []bson.ObjectID{one, two, foreign})
		require.NoError(t, werr)
		require.Len(t, week, 2, "another tenant's task is not read")
		for _, id := range []bson.ObjectID{one, two} {
			want, werr := reader.ForTask(acme, id)
			require.NoError(t, werr)
			// The stored rows give the same numbers as the answers themselves.
			answers, werr := usageReader{events}.UsageForTasks(acme, []bson.ObjectID{id})
			require.NoError(t, werr)
			exact := answers[id]
			assert.Zero(t, want.Sessions.Unsummed)
			assert.Equal(t, exact.UnpricedAnswers, want.Sessions.UnpricedAnswers)
			require.Len(t, want.Sessions.Models, 2)
			for i := range exact.Models {
				e, g := exact.Models[i], want.Sessions.Models[i]
				assert.InDelta(t, e.USD, g.USD, 1e-9)
				e.USD, g.USD = 0, 0
				assert.Equal(t, e, g)
			}
			assert.InDelta(t, want.TotalUSD(), week[id].USD, 1e-9, "the weekly table shows the task page's number")
			assert.Equal(t, want.Partial(), week[id].Partial)
			for _, unit := range []string{"day", "hour"} {
				var usd float64
				var tokens int64
				for _, b := range bars(unit, time.UTC) {
					assert.NotEqual(t, foreign, b.TaskID, "another tenant's task")
					if b.TaskID == id {
						usd += b.USD
						tokens += b.UnpricedTokens
					}
				}
				require.Positive(t, usd)
				assert.InDelta(t, want.TotalUSD(), usd, 1e-9, unit)
				assert.Positive(t, tokens)
			}
		}
	}

	require.Equal(t, 4, pass(rollup), "the first pass reads everything")
	check()
	require.Less(t, pass(rollup), 4, "the next one only what is new")
	check()

	upload("acme", "s1", 44) // the session went on
	pages.list = nil
	pass(rollup)
	check()
	require.Equal(t, []string{"acme " + project.Hex()}, pages.list, "only what changed is announced")
	pages.list = nil
	pass(rollup)
	require.Empty(t, pages.list, "a pass that finds the same numbers says nothing")

	_, err = ses.Collection("spend_hours").UpdateMany(bg, bson.M{}, bson.M{"$set": bson.M{"usd": 99}})
	require.NoError(t, err)
	require.Equal(t, 4, pass(rollup.WithPrices("2027-01-01")), "other prices: everything again")
	check()

	// Rows from before the models were kept: said to be missing, then made again.
	_, err = ses.Collection("spend_hours").UpdateMany(bg, bson.M{}, bson.M{"$unset": bson.M{"models": 1}})
	require.NoError(t, err)
	_, err = ses.Collection("spend_marks").UpdateMany(bg, bson.M{}, bson.M{"$set": bson.M{"prices": "2027-01-01"}})
	require.NoError(t, err)
	old, err := reader.ForTask(acme, one)
	require.NoError(t, err)
	assert.Equal(t, 2, old.Sessions.Unsummed)
	assert.True(t, old.Partial())
	require.Equal(t, 4, pass(rollup), "rows of an older shape: everything again")
	check()

	// 22:10 UTC is the next day in Kyiv.
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	require.NoError(t, err)
	first := start.AddDate(0, 0, 9)
	for _, b := range bars("day", kyiv) {
		if b.At.Before(first) {
			first = b.At
		}
	}
	assert.Equal(t, time.Date(2026, 12, 21, 0, 0, 0, 0, kyiv).UTC(), first.UTC())
}
