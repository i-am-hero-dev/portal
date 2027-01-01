//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
)

const source = "session:a"

var (
	acme  = tenant.Set(context.Background(), "acme")
	other = tenant.Set(context.Background(), "other")
	ten   = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
)

// newHours starts a MongoDB of its own. after, when set, is called with the
// name of every command that succeeded.
func newHours(t *testing.T, after *func(command string)) (*storage.HourStorage, *mg.Session) {
	t.Helper()
	db, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Stop() })
	client, err := mongo.Connect(options.Client().ApplyURI(db.URI).SetMonitor(&event.CommandMonitor{
		Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if after != nil && *after != nil {
				(*after)(e.CommandName)
			}
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(context.Background()) })
	ses := mg.NewSessionFromClient(client, db.Name("spend_hours"))
	s := storage.NewHourStorage(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s, ses
}

func row(project, task bson.ObjectID, hour int, usd float64) model.HourSpend {
	return model.HourSpend{ProjectID: project, TaskID: task, Hour: ten.Add(time.Duration(hour) * time.Hour), USD: usd}
}

// sum is what the chart shows for the project over the whole day.
func sum(ctx context.Context, t *testing.T, s *storage.HourStorage, project bson.ObjectID) float64 {
	t.Helper()
	bars, err := s.Bars(ctx, project, ten.Add(-10*time.Hour), ten.Add(14*time.Hour), "day", time.UTC)
	require.NoError(t, err)
	var usd float64
	for _, b := range bars {
		usd += b.USD
	}
	return usd
}

// Replace leaves only the new rows of the source, names the changed projects,
// and touches neither another source nor another tenant.
func TestHourStorage_Replace(t *testing.T) {
	s, _ := newHours(t, nil)
	one, two, task := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	replace := func(ctx context.Context, name string, rows ...model.HourSpend) []bson.ObjectID {
		t.Helper()
		changed, err := s.Replace(ctx, name, rows)
		require.NoError(t, err)
		return changed
	}
	first := []model.HourSpend{row(one, task, 0, 1), row(one, task, 1, 2)}
	assert.Equal(t, []bson.ObjectID{one}, replace(acme, source, first...))
	replace(acme, "run:b", row(one, task, 0, 10))
	replace(other, source, row(one, task, 0, 100))
	assert.Empty(t, replace(acme, source, first...), "the same rows change nothing")

	assert.Equal(t, []bson.ObjectID{one}, replace(acme, source, row(one, task, 1, 4), row(one, task, 2, 8)))
	assert.InDelta(t, 22, sum(acme, t, s, one), 1e-9, "hour 0 is gone, hour 1 is replaced, run:b stays")
	assert.InDelta(t, 100, sum(other, t, s, one), 1e-9)

	assert.ElementsMatch(t, []bson.ObjectID{one, two}, replace(acme, source, row(two, task, 1, 4)), "both projects of a row that changed its project")
	assert.InDelta(t, 10, sum(acme, t, s, one), 1e-9)
	assert.InDelta(t, 4, sum(acme, t, s, two), 1e-9)
	assert.Equal(t, []bson.ObjectID{two}, replace(acme, source))
	assert.Zero(t, sum(acme, t, s, two))
}

// A run that is cut between writing the new rows and deleting the old ones
// loses nothing: the new rows are there, the changed project is named, and the
// next run drops what is left of the old ones.
func TestHourStorage_ReplaceCutBeforeTheDelete(t *testing.T) {
	var after func(string)
	s, ses := newHours(t, &after)
	old, fresh, task := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err := s.Replace(acme, source, []model.HourSpend{row(old, task, 0, 1)})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(acme)
	defer cancel()
	after = func(command string) {
		if command == "update" {
			cancel()
		}
	}
	rows := []model.HourSpend{row(fresh, task, 1, 2)}
	changed, err := s.Replace(ctx, source, rows)
	require.ErrorIs(t, err, context.Canceled)
	after = nil
	assert.ElementsMatch(t, []bson.ObjectID{old, fresh}, changed)
	n, err := ses.Collection("spend_hours").CountDocuments(acme, bson.D{})
	require.NoError(t, err)
	require.EqualValues(t, 2, n, "the cut was between the two writes")

	changed, err = s.Replace(acme, source, rows)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{old}, changed)
	assert.Zero(t, sum(acme, t, s, old))
	assert.InDelta(t, 2, sum(acme, t, s, fresh), 1e-9)
}

// A write that stored only some of the rows names the project as well.
func TestHourStorage_ReplaceWritesOnlySomeRows(t *testing.T) {
	s, ses := newHours(t, nil)
	project, task := bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, ses.Collection("spend_hours").Database().RunCommand(acme, bson.D{
		{Key: "collMod", Value: "spend_hours"}, {Key: "validator", Value: bson.M{"usd": bson.M{"$lt": 5}}},
	}).Err())
	changed, err := s.Replace(acme, source, []model.HourSpend{row(project, task, 0, 1), row(project, task, 1, 9)})
	require.Error(t, err)
	assert.Equal(t, []bson.ObjectID{project}, changed)
	assert.InDelta(t, 1, sum(acme, t, s, project), 1e-9)
}

// Bars groups by the days of the time zone, includes from, excludes to, and
// answers nothing without a tenant.
func TestHourStorage_Bars(t *testing.T) {
	s, _ := newHours(t, nil)
	project, task := bson.NewObjectID(), bson.NewObjectID()
	unpriced := row(project, task, 12, 0) // 22:00 UTC is the next day in Kyiv
	unpriced.UnpricedTokens = 500
	_, err := s.Replace(acme, source, []model.HourSpend{row(project, task, 0, 1), row(project, task, 11, 2), unpriced})
	require.NoError(t, err)
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	require.NoError(t, err)

	bars, err := s.Bars(acme, project, ten, ten.Add(13*time.Hour), "day", kyiv)
	require.NoError(t, err)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, kyiv).UTC()
	for i := range bars {
		bars[i].At = bars[i].At.UTC()
	}
	assert.ElementsMatch(t, []model.TaskBar{
		{At: day, TaskID: task, USD: 3},
		{At: day.Add(24 * time.Hour), TaskID: task, UnpricedTokens: 500},
	}, bars)

	bars, err = s.Bars(acme, project, ten, ten.Add(11*time.Hour), "hour", time.UTC)
	require.NoError(t, err)
	require.Len(t, bars, 1)
	assert.Equal(t, ten, bars[0].At.UTC())
	_, err = s.Bars(context.Background(), project, ten, ten.Add(time.Hour), "hour", time.UTC)
	require.Error(t, err)
}

func TestHourStorage_ProjectsAndMark(t *testing.T) {
	s, ses := newHours(t, nil)
	project, mine, foreign := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for id, owner := range map[bson.ObjectID]string{mine: "acme", foreign: "other"} {
		_, err := ses.Collection("tasks").InsertOne(acme, bson.M{"_id": id, "tenantID": owner, "projectID": project})
		require.NoError(t, err)
	}
	got, err := s.Projects(acme, []bson.ObjectID{mine, foreign, bson.NewObjectID()})
	require.NoError(t, err)
	assert.Equal(t, map[bson.ObjectID]bson.ObjectID{mine: project}, got)

	mark, err := s.Mark(acme, "runs")
	require.NoError(t, err)
	assert.Equal(t, model.Mark{}, mark)
	want := model.Mark{At: ten, Prices: "2026-12-01", Failed: []model.FailedSource{{Tenant: "acme", Name: source, At: ten, Tries: 2, Next: ten.Add(time.Hour)}}}
	require.NoError(t, s.SetMark(acme, "runs", want))
	mark, err = s.Mark(acme, "runs")
	require.NoError(t, err)
	require.Len(t, mark.Failed, 1)
	mark.At, mark.Failed[0].At, mark.Failed[0].Next = mark.At.UTC(), mark.Failed[0].At.UTC(), mark.Failed[0].Next.UTC()
	assert.Equal(t, want, mark)
	want.Failed = nil
	require.NoError(t, s.SetMark(acme, "runs", want))
	mark, err = s.Mark(acme, "runs")
	require.NoError(t, err)
	assert.Empty(t, mark.Failed, "the last failed source is taken off")
	mark, err = s.Mark(acme, "sessions")
	require.NoError(t, err)
	assert.Equal(t, model.Mark{}, mark, "each kind has a mark of its own")
}

// The sums of the tasks asked for: rows of runs, of other tasks and of other
// tenants are left out, and the index serves the read.
func TestHourStorage_SessionSums(t *testing.T) {
	s, ses := newHours(t, nil)
	project, one, two, idle := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	replace := func(ctx context.Context, name string, rows ...model.HourSpend) {
		t.Helper()
		_, err := s.Replace(ctx, name, rows)
		require.NoError(t, err)
	}
	noPrice := row(project, one, 2, 0)
	noPrice.UnpricedTokens = 70
	replace(acme, source, row(project, one, 1, 2), noPrice, row(project, two, 1, 8))
	replace(acme, "session:b", row(project, one, 1, 3))
	replace(acme, "run:c", row(project, one, 1, 100))
	replace(other, source, row(project, one, 1, 1000))

	read := func() {
		got, err := s.SessionSums(acme, []bson.ObjectID{one, idle})
		require.NoError(t, err)
		assert.Equal(t, map[bson.ObjectID]model.HourSpend{one: {TaskID: one, USD: 5, UnpricedTokens: 70}}, got)
	}
	ops := mgtest.Profile(t, ses.Collection("x").Database(), "spend_hours", read)
	mgtest.RequireIndex(t, ops, "tenantID: 1, taskID: 1, source: 1")
}

// The rows of one task by session, with the models; runs, other tasks and other
// tenants are left out, a row without models is told, and the index serves it.
func TestHourStorage_TaskSessions(t *testing.T) {
	s, ses := newHours(t, nil)
	project, one, two := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	opus := eventmodel.ModelTokens{Model: "opus", Tokens: eventmodel.Tokens{In: 1, Out: 2, CacheRead: 3, Cache5m: 4, Cache1h: 5}, Answers: 6, USD: 7, Priced: true}
	fast := eventmodel.ModelTokens{Model: "opus", Fast: true, Answers: 1}
	with := func(r model.HourSpend, m ...eventmodel.ModelTokens) model.HourSpend {
		r.Models = m
		return r
	}
	replace := func(ctx context.Context, name string, rows ...model.HourSpend) []bson.ObjectID {
		t.Helper()
		changed, err := s.Replace(ctx, name, rows)
		require.NoError(t, err)
		return changed
	}
	replace(acme, source, with(row(project, one, 1, 7), opus), with(row(project, one, 2, 0), fast), with(row(project, two, 1, 7), opus))
	replace(acme, "session:b", row(project, one, 1, 3))
	replace(acme, "run:c", row(project, one, 1, 100))
	replace(other, "session:d", with(row(project, one, 1, 7), opus))

	ops := mgtest.Profile(t, ses.Collection("x").Database(), "spend_hours", func() {
		got, err := s.TaskSessions(acme, one)
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.ElementsMatch(t, []eventmodel.ModelTokens{opus, fast}, got["a"].Models)
		assert.False(t, got["a"].Incomplete)
		assert.Equal(t, model.SessionSpend{Incomplete: true}, got["b"])
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, taskID: 1, source: 1")

	assert.Equal(t, []bson.ObjectID{project}, replace(acme, "session:b", with(row(project, one, 1, 3), fast)), "the same dollars with other models is a change")
	assert.Empty(t, replace(acme, "session:b", with(row(project, one, 1, 3), fast)))
}
