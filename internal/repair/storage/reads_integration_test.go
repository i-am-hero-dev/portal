//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
)

func TestGetAndByRun(t *testing.T) {
	s := lanes(t)
	_, err := s.Get(t.Context(), alice, shop, 7)
	require.ErrorIs(t, err, repair.ErrNotFound)
	first := finished(t, s, look("h1", noon), "")
	l, err := s.ByRun(t.Context(), alice, first.RunID)
	require.NoError(t, err)
	assert.Equal(t, stored(t, s), l)
	_, err = s.ByRun(t.Context(), "bob", first.RunID)
	require.ErrorIs(t, err, repair.ErrNotFound)
	_, err = s.Get(t.Context(), "bob", shop, 7)
	require.ErrorIs(t, err, repair.ErrNotFound)
	reserved(t, s, look("h1", noon))
	_, err = s.ByRun(t.Context(), alice, first.RunID)
	require.ErrorIs(t, err, repair.ErrNotFound, "the lane moved on to another run")
}

// A run of any pull request of the task counts, until it was handed over.
func TestOwnedForTask(t *testing.T) {
	s := lanes(t)
	run := look("h1", noon)
	owned := func(tenantID string, task bson.ObjectID) bool {
		ok, err := s.OwnedForTask(t.Context(), tenantID, task)
		require.NoError(t, err)
		return ok
	}
	assert.False(t, owned(alice, run.TaskID))
	reserved(t, s, run)
	from := model.Reserved
	for _, phase := range model.Unfinished {
		moved(t, s, run, from, phase)
		assert.True(t, owned(alice, run.TaskID), phase)
		from = phase
	}
	assert.False(t, owned("bob", run.TaskID))
	assert.False(t, owned(alice, bson.NewObjectID()))
	moved(t, s, run, from, model.Done)
	assert.False(t, owned(alice, run.TaskID))
}

// More lanes than the first batch of a cursor holds, of two tenants. A lane that is done is
// listed only while its new head waits.
func TestUnsettled_ReachesEveryLane(t *testing.T) {
	s := lanes(t)
	const n = 120
	want := make(map[bson.ObjectID]bool, n+1)
	for i := range n {
		l := look("h1", noon)
		l.PR = 100 + i
		if i%2 == 1 {
			l.TenantID = "bob"
		}
		reserved(t, s, l)
		moved(t, s, l, model.Reserved, model.Unfinished[i%len(model.Unfinished)])
		want[l.RunID] = true
	}
	want[finished(t, s, look("h1", noon), "h2").RunID] = true
	settled := look("h1", noon)
	settled.PR = 8
	finished(t, s, settled, "")

	got, err := s.Unsettled(t.Context())
	require.NoError(t, err)
	require.Len(t, got, len(want))
	for i := range got {
		assert.True(t, want[got[i].RunID])
	}
}
