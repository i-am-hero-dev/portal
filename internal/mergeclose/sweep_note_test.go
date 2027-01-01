package mergeclose_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestSweepNote_NamesTheMergesAtTheClose(t *testing.T) {
	m := newMany(t)
	task := m.add("u1", "DEMO-1", true, mergedPR(1))
	_, err := m.sweep().Find(t.Context())
	require.NoError(t, err)
	m.recs["u1"][0].PRs = []model.PR{mergedPR(1), mergedPR(2)}
	closes(task, model.AutoMergeActor, m.kept[task.ID.Hex()].Since.Add(time.Hour))
	require.NoError(t, m.sweep().Note(t.Context()))
	require.Len(t, m.notes, 1)
	for _, n := range m.notes {
		assert.Equal(t, "- merged: #1 of acme/app, #2 of acme/app", n.Body)
	}
}

func TestSweepNote_ALaterMergeIsNotNamed(t *testing.T) {
	m := newMany(t)
	task := m.add("u1", "DEMO-1", true, mergedPR(1))
	_, err := m.sweep().Find(t.Context())
	require.NoError(t, err)
	at := m.kept[task.ID.Hex()].Since.Add(time.Hour)
	closes(task, model.AutoMergeActor, at)
	later := mergedPR(2)
	later.At = at.Add(time.Minute)
	m.recs["u1"][0].PRs = []model.PR{mergedPR(1), later}
	m.failOn = "DEMO-1"
	require.Error(t, m.sweep().Note(t.Context()))
	m.failOn = ""
	require.NoError(t, m.sweep().Note(t.Context()))
	require.Len(t, m.notes, 1)
	for _, n := range m.notes {
		assert.Equal(t, "- merged: #1 of acme/app", n.Body)
	}
}

func TestSweepNote_RecoversFromAFailedRead(t *testing.T) {
	m := newMany(t)
	first := m.add("u1", "DEMO-1", true, mergedPR(1))
	second := m.add("u1", "DEMO-2", true, mergedPR(2))
	_, err := m.sweep().Find(t.Context())
	require.NoError(t, err)
	for _, task := range []*taskmodel.Task{first, second} {
		closes(task, model.AutoMergeActor, m.kept[task.ID.Hex()].Since.Add(time.Hour))
	}
	m.unread = first.ID
	require.ErrorContains(t, m.sweep().Note(t.Context()), "DEMO-1")
	assert.Equal(t, []string{"DEMO-2"}, m.named())
	assert.Equal(t, []string{first.ID.Hex()}, slices.Collect(maps.Keys(m.kept)))
	m.unread = bson.ObjectID{}
	require.NoError(t, m.sweep().Note(t.Context()))
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, m.named())
	assert.Len(t, m.notes, 2)
	assert.Empty(t, m.kept)
}
