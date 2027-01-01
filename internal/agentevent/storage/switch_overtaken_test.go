//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reopenedThen releases B at 120 s and runs then after A's new interval is stored
// and before the look whether the session went on.
func reopenedThen(t *testing.T, then func(r *releaseRig)) *releaseRig {
	t.Helper()
	r, db := withFaults(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.tasks["B"].Claim = nil
	ran := false
	db.After("agent_session_tasks", 2, func() { ran = true; then(r) })
	byTool(r, 120, "B")
	require.True(t, ran)
	return r
}

func TestSwitchInterval_EndedBeforeTheLookAfterwards(t *testing.T) {
	r := reopenedThen(t, func(r *releaseRig) { r.release(122, "A", byTool) })
	r.works("")
	assert.Equal(t, []string{"A"}, r.covers(121))
	assert.Empty(t, r.covers(123))
}

// The second release moved the row and did not get to the interval yet.
func TestSwitchInterval_LetGoBeforeTheLookAfterwards(t *testing.T) {
	r := reopenedThen(t, func(r *releaseRig) {
		r.tasks["A"].Claim = nil
		row, err := r.store.FindSession(r.ctx, "s1")
		require.NoError(t, err)
		moved, err := r.store.MoveBinding(r.ctx, row, nil, r.at(122))
		require.NoError(t, err)
		require.True(t, moved)
	})
	r.works("")
	assert.Equal(t, []string{"A"}, r.covers(121))
	assert.Equal(t, []string{"A"}, r.covers(122))
	assert.Empty(t, r.covers(123), "A ends when its own release took the row off it")
}
