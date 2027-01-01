//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSettings_WhatTheHeartbeatKeeps(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	version := get().Version

	require.NoError(t, store.SetNotStarted(r.ctx, r.project, "no machine"))
	assert.Equal(t, "no machine", get().NotStarted)
	require.NoError(t, store.SetNotStarted(r.ctx, r.project, ""))
	assert.Empty(t, get().NotStarted)

	at := r.now.Truncate(time.Millisecond)
	require.NoError(t, store.SetChecked(r.ctx, r.project, at, 3))
	assert.True(t, get().CheckedAt.Equal(at))
	assert.Equal(t, 3, get().CheckedKnown)
	assert.Equal(t, version, get().Version, "a save that was read before is not refused for them")

	// A project without settings gets none.
	other := bson.NewObjectID()
	require.NoError(t, store.SetNotStarted(r.ctx, other, "x"))
	require.NoError(t, store.SetChecked(r.ctx, other, at, 1))
	require.NoError(t, store.CloseDay(r.ctx, other, "2026-12-30"))
	n, err := r.ses.Collection("orchestrator_settings").CountDocuments(r.ctx, bson.M{"projectID": other})
	require.NoError(t, err)
	assert.Zero(t, n)
}

func TestCloseDay_NeverGoesBack(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	for _, c := range []struct{ close, want string }{
		{"2026-12-30", "2026-12-30"}, {"2026-12-29", "2026-12-30"}, {"2026-12-31", "2026-12-31"},
	} {
		require.NoError(t, store.CloseDay(r.ctx, r.project, c.close))
		assert.Equal(t, c.want, get().ClosedDay)
	}
}
