//go:build integration

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/pace/mocks"
	"iamhero.dev/internal/pace/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// What the reads return is counted into the row that is stored.
func TestCount_FromTheStoredRecords(t *testing.T) {
	ctx, project, id := tenant.Set(context.Background(), "acme"), bson.NewObjectID(), bson.NewObjectID()
	tasks, deliveries := mocks.NewTasks(t), mocks.NewDeliveries(t)
	rollbacks, store := mocks.NewRollbacks(t), mocks.NewStore(t)
	c, err := New(Config{Tasks: tasks, Deliveries: deliveries, Rollbacks: rollbacks, Store: store})
	require.NoError(t, err)
	at := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return at }

	task := func(kind string) []taskmodel.Task {
		return []taskmodel.Task{{ID: id, Type: kind, StatusHistory: []taskmodel.StatusChange{
			{From: "todo", To: "in_progress", ChangedAt: at.Add(-10 * time.Hour)}, {From: "review", To: "done", ChangedAt: at.Add(-5 * time.Hour)}}}}
	}
	since := func(began time.Time) { // the reads cover what the count's own time says
		rollbacks.EXPECT().Rollbacks(ctx, project, model.Since(began)).Return([]time.Time{at.Add(-time.Hour)}, nil).Once()
	}
	deliveries.EXPECT().ByTasks(ctx, []bson.ObjectID{id}).Return([]deliverymodel.Delivery{{TaskID: id, TaskKey: "DEMO-1", ProjectID: project,
		Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: "a", OnDefault: true, ReleasedAt: at.Add(-4 * time.Hour)}}}}, nil)
	var put []*model.Row
	store.EXPECT().Put(ctx, mock.Anything).Run(func(_ context.Context, row *model.Row) { put = append(put, row) }).Return(nil)

	tasks.EXPECT().MovedAroundDone(ctx, project, model.Since(at)).Return(task(taskmodel.TypeBug), nil).Once()
	since(at)
	require.NoError(t, c.Count(ctx, project))
	require.Len(t, put, 1)
	six := 6.0
	assert.Equal(t, project, put[0].ProjectID)
	assert.Equal(t, model.Week{Done: 1, Timed: 1, MedianHours: &six, Repairs: 1, Rollbacks: 1}, put[0].This)
	assert.Equal(t, model.Week{}, put[0].Before)
	assert.Equal(t, "2026-12-30", put[0].Day)

	// Two counts of one millisecond: each row says when its count began.
	for i, step := range []struct {
		began time.Duration
		kind  string
	}{{900 * time.Microsecond, taskmodel.TypeDocs}, {100 * time.Microsecond, taskmodel.TypeBug}} {
		began := at.Add(step.began)
		c.now = func() time.Time { return began }
		tasks.EXPECT().MovedAroundDone(ctx, project, model.Since(began)).Return(task(step.kind), nil).Once()
		since(began)
		require.NoError(t, c.Count(ctx, project))
		require.Len(t, put, i+2)
		assert.Equal(t, began.UnixNano(), put[i+1].Begun)
	}
	assert.Zero(t, put[1].This.Repairs)
	assert.Equal(t, 1, put[2].This.Repairs)
}

func TestNew_NeedsEverything(t *testing.T) {
	_, err := New(Config{})
	require.Error(t, err)
}
