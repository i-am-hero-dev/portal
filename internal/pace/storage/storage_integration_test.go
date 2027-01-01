//go:build integration

package storage

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/pace"
	"iamhero.dev/internal/pace/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

var (
	acme  = tenant.Set(context.Background(), "acme")
	other = tenant.Set(context.Background(), "other")
	three = time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
)

func store(t *testing.T) *Mongo {
	t.Helper()
	s := New(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

// counted is a row that says when it was counted: done is the minute.
func counted(project bson.ObjectID, minute int) *model.Row {
	at := three.Add(time.Duration(minute) * time.Minute)
	return &model.Row{ProjectID: project, Day: at.Format(time.DateOnly), CountedAt: at, Begun: at.UnixNano(), This: model.Week{Done: minute}}
}

func rows(t *testing.T, s *Mongo) int64 {
	t.Helper()
	n, err := s.rows.CountDocuments(context.Background(), bson.D{})
	require.NoError(t, err)
	return n
}

func TestStore_AnOlderCountDoesNotReplaceANewerOne(t *testing.T) {
	s, project := store(t), bson.NewObjectID()
	for _, step := range []struct{ put, want int }{{2, 2}, {1, 2}, {3, 3}} {
		require.NoError(t, s.Put(acme, counted(project, step.put)))
		got, err := s.Latest(acme, project)
		require.NoError(t, err)
		assert.Equal(t, step.want, got.This.Done)
	}
	assert.EqualValues(t, 1, rows(t, s))
}

// Both have the same time in the database.
func TestStore_TwoCountsOfOneMillisecond(t *testing.T) {
	s, project := store(t), bson.NewObjectID()
	for _, step := range []struct{ put, want int }{{900, 900}, {100, 900}, {901, 901}, {901, 901}, {900, 901}} {
		at := three.Add(time.Duration(step.put) * time.Microsecond)
		row := model.Count(project, at, nil, nil, nil)
		row.This.Done = step.put
		require.NoError(t, s.Put(acme, row))
		got, err := s.Latest(acme, project)
		require.NoError(t, err)
		assert.Equal(t, step.want, got.This.Done)
		assert.True(t, three.Equal(got.CountedAt))
	}
	assert.EqualValues(t, 1, rows(t, s))
}

func TestStore_ManyAtOnce(t *testing.T) {
	s := store(t)
	for range 20 {
		project := bson.NewObjectID()
		var wg sync.WaitGroup
		for minute := range 10 {
			wg.Go(func() { assert.NoError(t, s.Put(acme, counted(project, minute))) })
		}
		wg.Wait()
		got, err := s.Latest(acme, project)
		require.NoError(t, err)
		require.Equal(t, 9, got.This.Done)
	}
	assert.EqualValues(t, 20, rows(t, s))
}

func TestStore_TheSameCountAgain(t *testing.T) {
	s, project, hours := store(t), bson.NewObjectID(), 4.5
	row := counted(project, 1)
	row.Before = model.Week{Done: 5, NotLive: 1, Timed: 4, MedianHours: &hours, Repairs: 2, Rollbacks: 1, Reopened: 1, Enough: true}
	require.NoError(t, s.Put(acme, row))
	require.NoError(t, s.Put(acme, row))
	got, err := s.Latest(acme, project)
	require.NoError(t, err)
	assert.Equal(t, row.Before, got.Before)
	assert.Nil(t, got.This.MedianHours, "no median is not a median of 0")
	assert.EqualValues(t, 1, rows(t, s))
}

func TestStore_ARowPerTenantProjectAndDay(t *testing.T) {
	s, project := store(t), bson.NewObjectID()
	_, err := s.Latest(acme, project)
	require.ErrorIs(t, err, pace.ErrNotCounted)
	const day = 24 * 60
	require.NoError(t, s.Put(acme, counted(project, day)))
	require.NoError(t, s.Put(acme, counted(project, 1))) // a late count of the day before
	require.NoError(t, s.Put(other, counted(project, 2)))
	require.NoError(t, s.Put(acme, counted(bson.NewObjectID(), 3)))
	assert.EqualValues(t, 4, rows(t, s))
	got, err := s.Latest(acme, project)
	require.NoError(t, err)
	assert.Equal(t, day, got.This.Done, "the newest day")
}

func TestMovedAroundDone(t *testing.T) {
	s, project := store(t), bson.NewObjectID()
	add := func(key, from, to string, at time.Time, change func(*taskmodel.Task)) {
		task := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: project, Key: key, Type: taskmodel.TypeBug,
			StatusHistory: []taskmodel.StatusChange{
				{From: "todo", To: "in_progress", ChangedAt: three.AddDate(0, -2, 0)}, {From: from, To: to, ChangedAt: at}, {From: "review", To: "todo", ChangedAt: three}}}
		if change != nil {
			change(task)
		}
		_, err := s.tasks.InsertOne(context.Background(), task)
		require.NoError(t, err)
	}
	add("DEMO-1", "review", "done", three, nil)
	add("DEMO-2", "done", "in_progress", three, nil)
	add("DEMO-3", "review", "done", three.Add(-time.Millisecond), nil) // only another move is later
	add("DEMO-4", "review", "cancelled", three, nil)
	add("DEMO-8", "cancelled", "todo", three, nil)
	add("DEMO-5", "review", "done", three, func(t *taskmodel.Task) { t.DeletedAt = &three })
	add("DEMO-6", "review", "done", three, func(t *taskmodel.Task) { t.TenantID = "other" })
	add("DEMO-7", "review", "done", three, func(t *taskmodel.Task) { t.ProjectID = bson.NewObjectID() })

	got, err := s.MovedAroundDone(acme, project, three)
	require.NoError(t, err)
	require.Len(t, got, 3)
	for i := range got {
		assert.Equal(t, taskmodel.TypeBug, got[i].Type)
		assert.Len(t, got[i].StatusHistory, 3, "the whole history: the start may be long ago")
	}
}

// Activities call both: without a tenant they neither panic nor touch the rows of others.
func TestStore_NoTenantIsRefused(t *testing.T) {
	s, project := store(t), bson.NewObjectID()
	_, err := s.tasks.InsertOne(context.Background(), &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: project,
		StatusHistory: []taskmodel.StatusChange{{From: "review", To: "done", ChangedAt: three}}})
	require.NoError(t, err)
	require.NoError(t, s.Put(acme, counted(project, 1)))
	assert.NotPanics(t, func() {
		got, ferr := s.MovedAroundDone(context.Background(), project, three)
		assert.Nil(t, got)
		assert.Equal(t, 401, errx.HTTPStatus(ferr))
		assert.Equal(t, 401, errx.HTTPStatus(s.Put(context.Background(), counted(project, 2))))
	})
	assert.EqualValues(t, 1, rows(t, s))
	row, err := s.Latest(acme, project)
	require.NoError(t, err)
	assert.Equal(t, 1, row.This.Done)
}
