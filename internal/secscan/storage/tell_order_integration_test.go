//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/utc"
)

// A failed to be told at t1 and t3, B at t2: the late mark of t1 leaves A behind B.
func TestMongo_ALateTellingMarkDoesNotMoveBack(t *testing.T) {
	r := newHoldRig(t)
	a, b := r.ended(t, 1, model.Held), r.ended(t, 2, model.HoldLive)
	at := utc.Now().Truncate(time.Millisecond)

	require.NoError(t, r.store.TellTried(r.ctx, a.ID, at.Add(3*time.Minute)))
	require.NoError(t, r.store.TellTried(r.ctx, b.ID, at.Add(2*time.Minute)))
	require.NoError(t, r.store.TellTried(r.ctx, a.ID, at.Add(time.Minute)))

	left, err := r.store.ToTell(r.ctx, 10)
	require.NoError(t, err)
	require.Len(t, left, 2)
	assert.Equal(t, b.ID, left[0].ID)
	assert.Equal(t, at.Add(3*time.Minute), left[1].TellTriedAt.UTC())
}
