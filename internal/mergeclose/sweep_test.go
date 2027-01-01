package mergeclose_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestSweep_OnlyWhatIsLive(t *testing.T) {
	m := newMany(t)
	m.add("u2", "SHOP-1", true, mergedPR(3))
	m.add("u1", "DEMO-2", true, mergedPR(2))
	m.add("u1", "DEMO-1", true, mergedPR(1))
	m.add("u1", "DEMO-3", false, mergedPR(4))
	m.add("u1", "DEMO-4", true, mergedPR(5), model.PR{Repo: "acme/app", Number: 6, State: model.PROpen})
	m.add("u1", "DEMO-5", true)
	asks := func(key string, number int) {
		m.add("u1", key, false, mergedPR(7), model.PR{Repo: "acme/app", Number: 8, State: model.PROpen}).Questions = []taskmodel.Question{{ID: "Q1", MergePR: &taskmodel.PullRef{Repo: "acme/app", Number: number}}}
	}
	asks("DEMO-6", 7)
	asks("DEMO-7", 8)
	found, err := m.sweep().Find(t.Context())
	require.NoError(t, err)
	keys := make([]string, 0, len(found))
	for _, f := range found {
		keys = append(keys, f.TenantID+" "+f.Key+" "+f.Pulls)
	}
	assert.Equal(t, []string{"u1 DEMO-1 #1 of acme/app", "u1 DEMO-2 #2 of acme/app", "u1 DEMO-6 #7 of acme/app", "u2 SHOP-1 #3 of acme/app"}, keys)
	assert.Len(t, m.kept, 4)
}

// However many were closed, each has its entry, and one that fails stops no other.
func TestSweep_NamesEveryOne(t *testing.T) {
	m, want := newMany(t), []string{}
	for i := range 60 {
		task := m.add("u1", fmt.Sprintf("DEMO-%d", 100+i), true, mergedPR(1))
		m.keep(task)
		closes(task, model.AutoMergeActor, released) // the same millisecond
		want = append(want, task.Key)
	}
	m.failOn, m.lose = "DEMO-130", "DEMO-131"
	require.Error(t, m.sweep().Note(t.Context()))
	assert.Len(t, m.notes, 59)
	assert.Len(t, m.kept, 2, "not stored, or not known to be")
	m.failOn, m.lose = "", ""
	require.NoError(t, m.sweep().Note(t.Context()))
	assert.Equal(t, want, m.named())
	assert.Empty(t, m.kept)
	for _, n := range m.notes {
		assert.Equal(t, "DEMO", n.ProjectKey)
		assert.Equal(t, "- merged: #1 of acme/app", n.Body)
	}
}

// The hold ends after the note of the pass, and the look that follows closes the task.
func TestSweep_ALateCloseIsNamedOnce(t *testing.T) {
	m := newMany(t)
	task := m.add("u1", "DEMO-1", true, mergedPR(1))
	task.Status = taskmodel.StatusHold
	pass := func() {
		_, err := m.sweep().Find(t.Context())
		require.NoError(t, err)
		require.NoError(t, m.sweep().Note(t.Context()))
	}
	pass()
	assert.Empty(t, m.notes)
	first := m.kept[task.ID.Hex()].Since
	pass()
	assert.Equal(t, first, m.kept[task.ID.Hex()].Since, "it may have been closed since")

	closes(task, model.AutoMergeActor, first.Add(time.Hour))
	for range 2 {
		require.NoError(t, m.sweep().Note(t.Context()))
	}
	assert.Equal(t, []string{"DEMO-1"}, m.named())

	m.keep(task) // opened again, found again, closed again
	closes(task, model.AutoMergeActor, first.Add(48*time.Hour))
	require.NoError(t, m.sweep().Note(t.Context()))
	assert.Equal(t, []string{"DEMO-1", "DEMO-1"}, m.named())
}

func TestSweep_WhatIsDropped(t *testing.T) {
	m := newMany(t)
	for key, change := range map[string]func(*taskmodel.Task){
		"DEMO-1": func(k *taskmodel.Task) { closes(k, "alice", released.Add(time.Second)) },
		"DEMO-2": func(k *taskmodel.Task) { closes(k, model.AutoMergeActor, released.Add(-time.Millisecond)) },
		"DEMO-3": func(k *taskmodel.Task) { k.Status = taskmodel.StatusInProgress },
		"DEMO-4": func(k *taskmodel.Task) { k.ID = bson.NewObjectID() }, // deleted
	} {
		task := m.add("u1", key, true, mergedPR(1))
		m.keep(task)
		change(task)
	}
	m.keep(m.add("u1", "DEMO-5", true, mergedPR(1)))
	require.NoError(t, m.sweep().Note(t.Context()))
	assert.Empty(t, m.notes)
	require.Len(t, m.kept, 1)
	for _, n := range m.kept {
		assert.Equal(t, "DEMO-5", n.Key, "still in review")
	}
}
