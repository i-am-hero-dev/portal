//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// A save writes the settings of the form and leaves what only other writes set.
func TestSave_KeepsWhatOtherWritesSet(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	require.NoError(t, store.SetPaused(r.ctx, get(), true, nil))
	require.NoError(t, store.SetPaused(r.ctx, get(), false, nil))
	resumed := get()
	assert.False(t, resumed.WokenAt.IsZero())
	assert.Equal(t, model.EventResumed, resumed.WokenBy)
	require.NoError(t, store.SetPaused(r.ctx, get(), true, nil))
	woken := get()

	at := utc.Now().Truncate(time.Millisecond)
	require.NoError(t, store.MarkTold(r.ctx, r.project, model.NoticeNear, "2026-03-10", woken.LimitSince[model.NoticeNear]))
	require.NoError(t, store.CloseDay(r.ctx, r.project, "2026-03-09"))
	require.NoError(t, store.SetNotStarted(r.ctx, r.project, "no machine"))
	require.NoError(t, store.SetChecked(r.ctx, r.project, at, 3))

	next := *get()
	next.Executors, next.Paused, next.WokenAt, next.WokenBy = 7, false, time.Time{}, ""
	next.WarnedDay, next.ClosedDay, next.NotStarted, next.CheckedAt, next.Changes = "", "", "", time.Time{}, nil
	version := next.Version
	require.NoError(t, store.Save(r.ctx, &next, &orchestrator.Saving{}))

	got := get()
	assert.Equal(t, 7, got.Executors)
	assert.Equal(t, version+1, got.Version)
	assert.True(t, got.Paused, "only a save that says so writes the pause")
	assert.True(t, got.WokenAt.Equal(woken.WokenAt))
	assert.Equal(t, woken.WokenBy, got.WokenBy)
	assert.Equal(t, "2026-03-10", got.WarnedDay)
	assert.Equal(t, "2026-03-09", got.ClosedDay)
	assert.Equal(t, "no machine", got.NotStarted)
	assert.True(t, got.CheckedAt.Equal(at))
	require.Len(t, got.Changes, 1)
}
