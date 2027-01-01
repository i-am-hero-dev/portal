package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
)

// A claim or a hold lands between the run's start and the task's: the start is refused,
// also when the runner asks again; and the opposite order, the start first, wins.
// What takes the grant and the start: task storage TestStartRepair_NotAfterATakeover.
func TestTakeover_InsideAuthorize(t *testing.T) {
	t.Run("claim or hold", func(t *testing.T) {
		r := newRig(t)
		r.revoked(r.lane(model.Made), 1)
	})
	t.Run("the start first", func(t *testing.T) {
		r := newRig(t)
		r.authorizes(r.lane(model.Made), 1, true)
		require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1))
	})
}

// A runner takes the run the moment it is inserted: the task is made already, so it starts.
func TestAuthorize_RightAfterInsert(t *testing.T) {
	r := newRig(t)
	l, run := r.admits() // the insert is expected only after the lane is made
	assert.Equal(t, l.RunID, run.ID)
	r.authorizes(l, 1, true)
	require.NoError(t, r.svc.Authorize(r.ctx, alice, l.RunID, machine, 1))
}
