//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverystorage "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/pace/model"
	releasemodel "iamhero.dev/internal/release/model"
	releasestorage "iamhero.dev/internal/release/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The records as the other parts of iamhero store them, down to the stored row.
func TestCount_FromTheStoredRecords(t *testing.T) {
	ses, ctx, project := dockermongo.OwnDatabase(t), tenant.Set(context.Background(), "acme"), bson.NewObjectID()
	store, deliveries, marks := New(ses), deliverystorage.New(ses), releasestorage.NewMarks(ses)
	for _, s := range []interface{ EnsureIndexes(context.Context) error }{store, deliveries, marks} {
		require.NoError(t, s.EnsureIndexes(ctx))
	}
	at := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	// The reads and the write of a count that begins at the given time.
	count := func(at time.Time) {
		t.Helper()
		tasks, err := store.MovedAroundDone(ctx, project, model.Since(at))
		require.NoError(t, err)
		ids := make([]bson.ObjectID, len(tasks))
		for i := range tasks {
			ids[i] = tasks[i].ID
		}
		delivered, err := deliveries.ByTasks(ctx, ids)
		require.NoError(t, err)
		rollbacks, err := marks.Rollbacks(ctx, project, model.Since(at))
		require.NoError(t, err)
		require.NoError(t, store.Put(ctx, model.Count(project, at, tasks, delivered, rollbacks)))
	}

	id := bson.NewObjectID()
	_, err := ses.Collection("tasks").InsertOne(ctx, &taskmodel.Task{ID: id, TenantID: "acme", ProjectID: project, Key: "DEMO-1", Type: taskmodel.TypeBug,
		StatusHistory: []taskmodel.StatusChange{
			{From: "todo", To: "in_progress", ChangedAt: at.Add(-10 * time.Hour)}, {From: "review", To: "done", ChangedAt: at.Add(-5 * time.Hour)}}})
	require.NoError(t, err)
	require.NoError(t, deliveries.Save(ctx, &deliverymodel.Delivery{TaskID: id, TaskKey: "DEMO-1", ProjectID: project,
		Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: "a", OnDefault: true, ReleasedAt: at.Add(-4 * time.Hour)}}}))
	for i, m := range []releasemodel.Mark{
		{ProjectID: project, RollbackID: "r1", At: at.Add(-time.Hour)},
		{ProjectID: project, RollbackID: "r2", At: at.AddDate(0, 0, -15)},
		{ProjectID: project, RollbackID: "r5", At: model.Since(at).Add(-time.Minute)},
		{ProjectID: project, RollbackID: "r5", At: model.Since(at).Add(time.Minute)}, // still the old one
		{ProjectID: project, At: at.Add(-time.Hour)},
		{ProjectID: bson.NewObjectID(), RollbackID: "r3", At: at.Add(-time.Hour)},
	} {
		m.Kind, m.SHA = releasemodel.KindHold, string(rune('a'+i))
		require.NoError(t, marks.Add(ctx, &m))
	}
	require.NoError(t, marks.Add(tenant.Set(ctx, "other"), &releasemodel.Mark{ProjectID: project, Kind: releasemodel.KindHold, SHA: "z", RollbackID: "r4", At: at}))

	count(at)
	got, err := store.Latest(ctx, project)
	require.NoError(t, err)
	six := 6.0
	assert.Equal(t, model.Week{Done: 1, Timed: 1, MedianHours: &six, Repairs: 1, Rollbacks: 1}, got.This)
	assert.Equal(t, model.Week{}, got.Before)
	assert.Equal(t, "2026-12-30", got.Day)

	// Two counts of one millisecond, the one that began first stores last.
	for _, step := range []struct {
		began time.Duration
		kind  string
	}{{900 * time.Microsecond, taskmodel.TypeDocs}, {100 * time.Microsecond, taskmodel.TypeBug}} {
		_, err = ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: bson.D{{Key: "type", Value: step.kind}}}})
		require.NoError(t, err)
		count(at.Add(step.began))
	}
	got, err = store.Latest(ctx, project)
	require.NoError(t, err)
	assert.Zero(t, got.This.Repairs, "the row of the count that began last")
}
