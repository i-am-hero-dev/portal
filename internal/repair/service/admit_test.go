package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// otherLook runs a whole second look of h1 while the first one is on its way, and then
// sets what the first one finds after its lost reservation.
func (r *rig) otherLook(won *bson.ObjectID) func() {
	return func() {
		l, _ := r.admits()
		*won = l.RunID
		r.get(l)
		r.watches(l, runmodel.RunQueued)
	}
}

// A webhook and a tick judge the same conflict at once: one run id, one run, one
// registration, one run of the day.
func TestAdmit_TwoLooksAtOnce(t *testing.T) {
	r := newRig(t)
	var first bson.ObjectID
	mine := &model.Lane{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(mine, false, r.otherLook(&first))
	got, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, first, got)
	assert.NotEqual(t, mine.RunID, got)
}

// The second look lost the write to the first one between its read and its write: it gets
// the first one's run, not ErrBusy, and its run of the day goes back.
func TestAdmit_SameHeadAfterLostCAS(t *testing.T) {
	r := newRig(t)
	var first bson.ObjectID
	r.free(nil, "h1")
	r.mayRun(nil).Run(then(func() {
		r.otherLook(&first)()
		r.reserve(&model.Lane{}, false)
	}))
	second, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, first, second)
}

// Activities and the sweep have no session: the service scopes the task writes itself.
func TestAdmit_WithoutATenantInTheContext(t *testing.T) {
	r := newRig(t)
	l, run := r.admitsAt(nil, "h1")
	_, err := r.svc.Admit(context.Background(), r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, model.Made, l.Phase)
	r.read(r.review())
	r.runRead(run)
	r.sweep(l)
}
