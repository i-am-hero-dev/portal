package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

// brokenStore cannot save the record of one task.
type brokenStore struct {
	racingStore
	broken bson.ObjectID
}

func (b *brokenStore) Save(ctx context.Context, d *model.Delivery) error {
	if d.TaskID == b.broken {
		return errors.New("no primary")
	}
	return b.racingStore.Save(ctx, d)
}

// The merge reads the record of its own task only, so what that one says counts,
// also when the record of the other task cannot be saved.
func TestService_PRHold_TheOtherRecordIsNotSaved(t *testing.T) {
	w := newHoldWorld(t)
	st := &brokenStore{racingStore: racingStore{memStore: w.store}, broken: w.also}
	w.svc.cfg.Storage = st
	pr, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.NoError(t, err)
	id := pr.Hold().ID
	assert.Equal(t, id, w.pr(t, w.own).Hold().ID)
	assert.Nil(t, w.pr(t, w.also).Hold())

	st.broken = bson.NilObjectID
	_, err = w.svc.HoldPR(w.ctx, w.proj, "", 7, "again")
	require.ErrorIs(t, err, delivery.ErrOnHold)
	require.NotNil(t, w.pr(t, w.also).Hold(), "the copy is made up for")
	assert.Equal(t, id, w.pr(t, w.also).Hold().ID)

	// Its own task learns of a push that the other record misses.
	require.NoError(t, w.svc.change(w.ctx, &model.Delivery{TaskID: w.own}, func(d *model.Delivery) bool {
		d.SetPR(&model.PR{Repo: "acme/app", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a2"})
		return true
	}))
	st.broken = w.also
	_, cleared, err := w.svc.ClearPRHold(w.ctx, w.proj, id.Hex(), true)
	require.NoError(t, err)
	assert.NotNil(t, cleared.ClearedAt)
	require.Len(t, w.auto.got, 1, "judged although the copy was not saved")
	assert.Equal(t, "a2", w.auto.got[0].SHA)
	require.NotNil(t, w.pr(t, w.also).Hold())

	// The page of the other task still shows it: clearing it there ends it, and the
	// head that its own task knows is judged.
	st.broken = bson.NilObjectID
	pr, _, err = w.svc.ClearPRHold(w.ctx, w.proj, id.Hex(), true)
	require.NoError(t, err)
	assert.Equal(t, "a2", pr.HeadSHA)
	assert.Nil(t, w.pr(t, w.also).Hold())
	require.Len(t, w.auto.got, 2)
	assert.Equal(t, "a2", w.auto.got[1].SHA)
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, id.Hex(), true)
	require.ErrorIs(t, err, delivery.ErrNoHold)
}

func TestService_PRHold_ItsOwnRecordIsNotSaved(t *testing.T) {
	w := newHoldWorld(t)
	st := &brokenStore{racingStore: racingStore{memStore: w.store}, broken: w.own}
	w.svc.cfg.Storage = st
	_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.Error(t, err)
	assert.Nil(t, w.pr(t, w.also).Hold(), "no copy of a hold that is not in force")
	st.broken = bson.NilObjectID
	pr, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.NoError(t, err)
	st.broken = w.own
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, pr.Hold().ID.Hex(), true)
	require.Error(t, err)
	assert.NotNil(t, w.pr(t, w.own).Hold())
	assert.NotNil(t, w.pr(t, w.also).Hold())
	assert.Empty(t, w.auto.got)
}

// The record of the other task misses that a hold was cleared and that another one
// was set. The next clear, of a hold it never had, brings it up to date.
func TestService_PRHold_TheOtherRecordMissesTwoHolds(t *testing.T) {
	w := newHoldWorld(t)
	st := &brokenStore{racingStore: racingStore{memStore: w.store}}
	w.svc.cfg.Storage = st
	first, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "first")
	require.NoError(t, err)
	st.broken = w.also
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, first.Hold().ID.Hex(), true)
	require.NoError(t, err)
	second, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "second")
	require.NoError(t, err)
	assert.Equal(t, first.Hold().ID, w.pr(t, w.also).Hold().ID, "it still shows the first")

	st.broken = bson.NilObjectID
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, second.Hold().ID.Hex(), true)
	require.NoError(t, err)
	assert.Nil(t, w.pr(t, w.also).Hold())
	assert.Equal(t, w.pr(t, w.own).Holds, w.pr(t, w.also).Holds)
}

// The other record shows a hold so old that its own task has dropped it: clearing
// it there finds nothing in force, and takes it off the page.
func TestService_ClearPRHold_ItsOwnTaskHasDroppedIt(t *testing.T) {
	w := newHoldWorld(t)
	st := &brokenStore{racingStore: racingStore{memStore: w.store}}
	w.svc.cfg.Storage = st
	first, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "first")
	require.NoError(t, err)
	st.broken = w.also
	id := first.Hold().ID
	old := id
	for range model.MaxPRHolds {
		_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, old.Hex(), true)
		require.NoError(t, err)
		next, herr := w.svc.HoldPR(w.ctx, w.proj, "", 7, "later")
		require.NoError(t, herr)
		old = next.Hold().ID
	}
	st.broken = bson.NilObjectID
	judged, now := len(w.auto.got), w.pr(t, w.own).Hold().ID
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, id.Hex(), true)
	require.ErrorIs(t, err, delivery.ErrNoHold)
	assert.Len(t, w.auto.got, judged, "nothing ended")
	require.NotNil(t, w.pr(t, w.also).Hold())
	assert.Equal(t, now, w.pr(t, w.also).Hold().ID, "it shows the hold in force")
}

// Only the record of the task that iamhero merges a pull request for accepts a
// hold. Who reads the records before that task has the pull request is refused, so
// two callers never write to two records.
func TestService_PRHold_OnlyTheTaskItIsMergedForAccepts(t *testing.T) {
	w := newHoldWorld(t)
	own, also := w.store["u1"+w.own.Hex()], w.store["u1"+w.also.Hex()]
	for _, branch := range []string{"fix-it", "feature/DEMO-1-form"} {
		own.PRs[0].Branch, also.PRs[0].Branch = branch, branch
		_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
		require.ErrorContains(t, err, "nothing to put on hold", branch)
	}
	own.PRs[0].Branch, also.PRs[0].Branch = "hero/DEMO-1", "hero/DEMO-1"

	// The first caller sees only the other task. Its own one begins to track the pull
	// request, and a second caller is through before the first goes on.
	late := &lateStore{memStore: w.store, hidden: w.own}
	w.svc.cfg.Storage = late
	late.after = func() {
		late.hidden = bson.NilObjectID
		_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "second")
		require.NoError(t, err)
	}
	_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "first")
	require.ErrorContains(t, err, "as the work of DEMO-1")
	_, err = w.svc.HoldPR(w.ctx, w.proj, "", 7, "first, again")
	require.ErrorIs(t, err, delivery.ErrOnHold)
	require.Len(t, w.pr(t, w.own).Holds, 1)
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, w.pr(t, w.own).Hold().ID.Hex(), true)
	require.NoError(t, err)
	assert.Nil(t, w.pr(t, w.own).Hold())
	assert.Nil(t, w.pr(t, w.also).Hold())
}

// Two callers have both read the records before either saves.
func TestService_PRHold_TwoAtOnce(t *testing.T) {
	w := newHoldWorld(t)
	race := &racingStore{memStore: w.store}
	w.svc.cfg.Storage = race
	race.between = func() {
		_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "second")
		require.NoError(t, err)
	}
	_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "first")
	require.ErrorIs(t, err, delivery.ErrOnHold)
	for _, id := range []bson.ObjectID{w.own, w.also} {
		require.Len(t, w.pr(t, id).Holds, 1)
	}
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, w.pr(t, w.own).Hold().ID.Hex(), true)
	require.NoError(t, err)
	assert.Nil(t, w.pr(t, w.own).Hold())
	assert.Nil(t, w.pr(t, w.also).Hold())
}

func TestService_ClearPRHold_ItsOwnTaskIsGone(t *testing.T) {
	w := newHoldWorld(t)
	held, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.NoError(t, err)
	delete(w.store, "u1"+w.own.Hex())
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, held.Hold().ID.Hex(), true)
	require.NoError(t, err)
	assert.Nil(t, w.pr(t, w.also).Hold())
}

// lateStore does not show the pull requests of one task, and runs after once the
// records were read.
type lateStore struct {
	memStore
	hidden bson.ObjectID
	after  func()
}

func (l *lateStore) WithPR(ctx context.Context, projectID bson.ObjectID, number int) ([]model.Delivery, error) {
	recs, err := l.memStore.WithPR(ctx, projectID, number)
	recs = slices.DeleteFunc(recs, func(d model.Delivery) bool { return d.TaskID == l.hidden })
	if then := l.after; then != nil {
		l.after = nil
		then()
	}
	return recs, err
}
