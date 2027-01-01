package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Two pull requests of one task. While one hands the task over, the other one's look has
// won its own lane already: it gets no grant and no run before the end, and one after it.
func TestRefusal_AnotherPullRequestWaits(t *testing.T) {
	r := newRig(t)
	l, other := &model.Lane{}, r.lane(model.Reserved)
	other.PR, other.RunID = 8, bson.NewObjectID()
	r.refused("paused")
	r.refuse(l, true)
	r.handOver(l, 1, "", r.read(r.review()), r.current(at("h1")), r.sendBack(l, 1, "h1", nil, nil).Run(then(func() {
		handing := r.review()
		handing.Repair = &taskmodel.Repair{Handoff: &taskmodel.RepairHandoff{RunID: l.RunID, Try: 1}}
		r.byRun(other)
		r.read(r.review()) // deleted?
		r.current(at("h1"))
		r.grant(other, false)
		r.read(handing)
		require.NoError(t, r.svc.Ended(r.ctx, alice, other.RunID)) // no run is registered or inserted
	})))
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrRefused)
	r.makes(other, "h1")
	r.inserts(other, &runmodel.Run{}, "h1")
	r.sweep(copyOf(other))
}

// The other way round: the run of another pull request gets the task after the refusal read
// it as free. The refusal waits, and hands over when that run is over.
func TestRefusal_BehindAnotherPullRequestsRun(t *testing.T) {
	r := newRig(t)
	blog := r.ask("h1")
	blog.Repo = "acme/blog"
	refused := &model.Lane{}
	var shop *model.Lane
	gets := func() { r.lanes.EXPECT().Get(anyCtx, alice, "acme/blog", 7).Return(nil, repair.ErrNotFound).Once() }
	gets()
	r.owned(false)
	r.read(r.review())
	r.current(at("h1"))
	r.mayRun(errors.New("paused"))
	gets()
	r.owned(false)
	r.refuse(refused, true, func() {
		shop, _ = r.admits()
		held := r.review()
		held.Repair = &taskmodel.Repair{Grant: &shop.RunID}
		r.attempt(refused, 1, false, r.read(held))
	})
	_, err := r.svc.Admit(r.ctx, blog)
	require.ErrorIs(t, err, repair.ErrBusy)
	r.ends(shop, "h1")
	r.now = r.now.Add(2 * time.Minute)
	var repo string
	r.handOver(refused, 2, "", r.read(r.review()), r.current(at("h1")),
		r.sendBack(refused, 2, "h1", nil, nil).Run(func(args mock.Arguments) { repo = args.Get(1).(repair.PR).Repo }))
	r.sweep(refused)
	assert.Equal(t, "acme/blog", repo)
}
