package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
)

// A session claimed first: no run, nothing used, the guarded hand-over sees the claim and
// sends nothing back.
func TestAdmit_ClaimedMeanwhile(t *testing.T) {
	r := newRig(t)
	r.get(nil)
	r.owned(false)
	r.read(r.claimed())
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrTaken)
}

// The budget refuses while the run of this head owns the task: the run goes on. The
// budget is not even asked.
func TestAdmit_RefusalUnderAWorkingRun(t *testing.T) {
	r := newRig(t)
	l, run := r.admits()
	r.get(l)
	r.read(r.review())
	r.runRead(run)
	again, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, l.RunID, again)
}

// Two pull requests of one task: while the run of one holds it, the other waits, also
// when the budget says no; nothing is used or handed over for it.
func TestAdmit_AnotherPullRequestOfTheTask(t *testing.T) {
	r := newRig(t)
	r.admits()
	other := r.ask("b1")
	other.Repo = "acme/blog"
	for range 2 {
		r.lanes.EXPECT().Get(anyCtx, alice, "acme/blog", 7).Return(nil, repair.ErrNotFound).Twice()
		r.owned(true)
		_, err := r.svc.Admit(r.ctx, other)
		require.ErrorIs(t, err, repair.ErrBusy)
	}
}

// Two tasks on one pull request: while the run of one owns the lane, the other waits.
func TestAdmit_AnotherTaskOnThePullRequestWaits(t *testing.T) {
	r := newRig(t)
	l, _ := r.admits()
	other := r.ask("h1")
	other.TaskID = bson.NewObjectID()
	r.get(l)
	_, err := r.svc.Admit(r.ctx, other)
	require.ErrorIs(t, err, repair.ErrBusy)
}

// A budget refusal writes nothing and runs the guarded hand-over at once.
func TestAdmit_RefusedHandsOver(t *testing.T) {
	r := newRig(t)
	refused := &model.Lane{}
	r.free(nil, "h1")
	r.mayRun(errors.New("orchestrator paused"))
	r.get(nil)
	r.owned(false)
	r.refuse(refused, true)
	r.sendsBack(refused, 1, "h1")
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrRefused)
	assert.Equal(t, model.Ending, refused.Phase)
}
