package service

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

type holdWorld struct {
	svc       *Service
	store     memStore
	auto      *autoTrigger
	proj      bson.ObjectID
	own, also bson.ObjectID
	ctx       context.Context
}

// newHoldWorld has pull request 7 on the records of its own task and of one that
// its title names.
func newHoldWorld(t *testing.T) *holdWorld {
	w := &holdWorld{store: memStore{}, auto: &autoTrigger{}, proj: bson.NewObjectID(), own: bson.NewObjectID(), also: bson.NewObjectID()}
	svc, err := New(Config{Storage: w.store, Logger: zap.NewNop(), Installs: installs{}, Routes: routes{}, Tasks: tasks{}})
	require.NoError(t, err)
	svc.SetAutoMerge(w.auto)
	w.svc = svc
	w.ctx = actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "agent#1", Name: "bot", Type: actor.TypeAgent})
	for id, key := range map[bson.ObjectID]string{w.also: "DEMO-2", w.own: "DEMO-1"} {
		d := &model.Delivery{TaskID: id, TaskKey: key, ProjectID: w.proj}
		d.SetPR(&model.PR{Repo: "Acme/app", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a1"})
		require.NoError(t, w.store.Save(w.ctx, d))
	}
	return w
}

func (w *holdWorld) pr(t *testing.T, id bson.ObjectID) *model.PR {
	d, err := w.store.Find(w.ctx, id)
	require.NoError(t, err)
	return d.FindPR("acme/app", 7)
}

func TestService_HoldPR(t *testing.T) {
	w := newHoldWorld(t)
	pr, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, " waits  for the owner ")
	require.NoError(t, err)
	h := pr.Hold()
	require.NotNil(t, h)
	assert.Equal(t, "waits for the owner", h.Reason)
	assert.Equal(t, "agent#1", h.ByID)
	assert.Equal(t, h.ID, w.pr(t, w.also).Hold().ID, "every task of the pull request shows it")

	_, err = w.svc.HoldPR(w.ctx, w.proj, "acme/app", 7, "again")
	require.ErrorIs(t, err, delivery.ErrOnHold)

	// A push does not end it.
	require.NoError(t, w.svc.change(w.ctx, &model.Delivery{TaskID: w.own}, func(d *model.Delivery) bool {
		d.SetPR(&model.PR{Repo: "acme/app", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a2"})
		return true
	}))
	require.NotNil(t, w.pr(t, w.own).Hold())

	pr, cleared, err := w.svc.ClearPRHold(w.ctx, w.proj, h.ID.Hex(), true)
	require.NoError(t, err)
	assert.Equal(t, 7, pr.Number)
	assert.Equal(t, "agent#1", cleared.ClearedByID)
	assert.Nil(t, w.pr(t, w.own).Hold())
	assert.Nil(t, w.pr(t, w.also).Hold())
	require.Len(t, w.auto.got, 1, "judged again, once: as the work of its own task")
	assert.Equal(t, w.own, w.auto.got[0].TaskID)

	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, h.ID.Hex(), true)
	require.ErrorIs(t, err, delivery.ErrNoHold)
	_, err = w.svc.HoldPR(w.ctx, w.proj, "", 7, "a second one")
	require.NoError(t, err)
	assert.Len(t, w.pr(t, w.own).Holds, 2)
}

func TestService_HoldPR_Refused(t *testing.T) {
	w := newHoldWorld(t)
	for _, reason := range []string{" ", strings.Repeat("x", 301)} {
		_, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, reason)
		require.Error(t, err)
	}
	_, err := w.svc.HoldPR(w.ctx, w.proj, "", 8, "why")
	require.ErrorIs(t, err, delivery.ErrNoOpenPR)
	_, err = w.svc.HoldPR(w.ctx, bson.NewObjectID(), "", 7, "why")
	require.ErrorIs(t, err, delivery.ErrNoOpenPR, "another project")
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, "nothing", false)
	require.ErrorIs(t, err, delivery.ErrNoHold)

	// A merge that has started is not stopped, also one of a head that this
	// record does not know yet. One that GitHub never answered is over.
	own := w.store["u1"+w.own.Hex()]
	own.AutoMerges = []model.AutoMerge{{Repo: "acme/app", Number: 7, SHA: "a2", Outcome: model.AutoMergeMerging, At: w.svc.now()}}
	_, err = w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.ErrorIs(t, err, delivery.ErrMerging)
	assert.Nil(t, w.pr(t, w.also).Hold(), "nothing is held")
	own.AutoMerges[0].At = w.svc.now().Add(-5 * time.Minute)
	own.Finishes = []model.MergeFinish{{Repo: "acme/app", Number: 7, SHA: "a2"}}
	_, err = w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.ErrorIs(t, err, delivery.ErrMerging, "it is merged, only the task was not told")
	own.Finishes = nil
	person := actor.Set(w.ctx, actor.Actor{ID: "alice", Type: actor.TypeUser})
	pr, err := w.svc.HoldPR(person, w.proj, "", 7, "why")
	require.NoError(t, err)
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, pr.Hold().ID.Hex(), true)
	require.ErrorIs(t, err, delivery.ErrHeldByPerson)

	other := bson.NewObjectID()
	d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "WEB-1", ProjectID: other}
	d.SetPR(&model.PR{Repo: "acme/app", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a1"})
	require.NoError(t, w.store.Save(w.ctx, d))
	_, err = w.svc.HoldPR(w.ctx, other, "", 7, "why")
	require.ErrorContains(t, err, "as the work of DEMO-1", "its merge would not read this hold")

	own = w.store["u1"+w.own.Hex()] // a save replaced it
	own.PRs = append(own.PRs, model.PR{Repo: "acme/web", Number: 7, State: model.PROpen})
	_, err = w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.ErrorContains(t, err, "acme/app, acme/web")
}

func TestService_KeepCheck(t *testing.T) {
	w := newHoldWorld(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	run := func(sha, conclusion string, at time.Time) {
		t.Helper()
		require.NoError(t, w.svc.keepCheck(w.ctx, &model.Delivery{TaskID: w.own}, &delivery.CheckRun{Repo: "acme/app", SHA: sha, Name: "tests", Conclusion: conclusion, At: at}))
	}
	run("a1", "success", at)
	run("a1", "failure", at.Add(-time.Minute)) // an earlier run told late
	run("a0", "failure", at.Add(time.Minute))  // of another commit
	require.Len(t, w.pr(t, w.own).Checks, 1)
	assert.Equal(t, "success", w.pr(t, w.own).Checks[0].Conclusion)
	run("a1", "failure", at.Add(time.Minute))
	assert.Equal(t, "failure", w.pr(t, w.own).Checks[0].Conclusion)
}

// racingStore lets another writer save the record between the read and the save.
type racingStore struct {
	memStore
	between func()
}

// Find reads a copy, as a database does: a change that was not saved is gone.
func (r *racingStore) Find(ctx context.Context, id bson.ObjectID) (*model.Delivery, error) {
	d, err := r.memStore.Find(ctx, id)
	if err == nil {
		d.PRs = slices.Clone(d.PRs)
	}
	return d, err
}

func (r *racingStore) Save(ctx context.Context, d *model.Delivery) error {
	if first := r.between; first != nil {
		r.between = nil
		first()
		return delivery.ErrStale
	}
	return r.memStore.Save(ctx, d)
}

func TestService_HoldPR_AMergeBeginsBeforeTheSave(t *testing.T) {
	w := newHoldWorld(t)
	race := &racingStore{memStore: w.store}
	w.svc.cfg.Storage = race
	own := w.store["u1"+w.own.Hex()]
	race.between = func() {
		own.AutoMerges = []model.AutoMerge{{Repo: "acme/app", Number: 7, SHA: "a1", Outcome: model.AutoMergeMerging, At: w.svc.now()}}
	}
	pr, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.ErrorIs(t, err, delivery.ErrMerging)
	assert.Nil(t, pr)
	assert.Nil(t, w.pr(t, w.own).Hold())
	assert.Nil(t, w.pr(t, w.also).Hold())
}

func TestService_ClearPRHold_SomebodyElseWasFirst(t *testing.T) {
	w := newHoldWorld(t)
	held, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.NoError(t, err)
	race := &racingStore{memStore: w.store}
	w.svc.cfg.Storage = race
	race.between = func() {
		for _, id := range []bson.ObjectID{w.own, w.also} {
			d := w.store["u1"+id.Hex()]
			d.PRs = []model.PR{{Repo: "acme/app", Number: 7, State: model.PRClosed}}
		}
	}
	_, _, err = w.svc.ClearPRHold(w.ctx, w.proj, held.Hold().ID.Hex(), true)
	require.ErrorIs(t, err, delivery.ErrNoHold)
	assert.Empty(t, w.auto.got)
}

func TestService_ClearPRHold_JudgesTheHeadOfItsOwnTask(t *testing.T) {
	w := newHoldWorld(t)
	held, err := w.svc.HoldPR(w.ctx, w.proj, "", 7, "why")
	require.NoError(t, err)
	// The title no longer names the other task, so its record misses the push.
	require.NoError(t, w.svc.change(w.ctx, &model.Delivery{TaskID: w.own}, func(d *model.Delivery) bool {
		d.SetPR(&model.PR{Repo: "acme/app", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a2"})
		return true
	}))
	pr, _, err := w.svc.ClearPRHold(w.ctx, w.proj, held.Hold().ID.Hex(), true)
	require.NoError(t, err)
	assert.Equal(t, "a2", pr.HeadSHA)
	require.Len(t, w.auto.got, 1)
	assert.Equal(t, "a2", w.auto.got[0].SHA)
}
