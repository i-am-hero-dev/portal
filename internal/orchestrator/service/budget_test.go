package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// atNoon is a project whose clock stands at noon of today.
func atNoon(t *testing.T) (*world, time.Time) {
	w, now := newWorld(t), noon()
	w.clock = func() time.Time { return now }
	return w, now
}

// asKey is the context of a key of alice.
func asKey() context.Context {
	return actor.WithOwner(actor.Set(tenant.Set(context.Background(), "alice"), actor.Actor{ID: "tok#1", Type: actor.TypeAgent, Name: "manager · key 3f9a1c"}), "alice")
}

// The owner is warned once at 80% and told once at the limit, with who spent it.
func TestBudget_WarnsThenStops(t *testing.T) {
	w, now := atNoon(t)
	w.limits(30, nil)
	w.spends(16, 7.9)
	require.NoError(t, w.may(model.RoleOrchestrator))
	assert.Empty(t, w.notices, "23.90 of 30 is under 80%")

	w.spends(16.1, 7.9)
	w.day.Work.Recent = 6.1
	require.NoError(t, w.may(model.RoleOrchestrator))
	w.set.WarnedDay = model.NoticeDay(now) // as stored
	require.NoError(t, w.may(model.RoleOrchestrator))
	require.Equal(t, []model.Notice{model.NoticeNear}, w.kinds())
	n := w.notices[0]
	assert.InDelta(t, 24, n.Spent.USD, 1e-9)
	assert.InDelta(t, 16.1, n.WorkUSD, 1e-9)
	assert.InDelta(t, 7.9, n.ReviewsUSD, 1e-9)
	assert.InDelta(t, 3.05, n.PerHour, 1e-9, "6.10 USD in the two hours before noon")
	assert.WithinDuration(t, now.Add(118*time.Minute), n.RunsOut, time.Minute, "6 USD are left")

	w.spends(22.6, 7.9)
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrLimit)
	w.set.ToldDay = model.NoticeDay(now)
	require.ErrorIs(t, w.may(model.RoleOrchestrator), orchestrator.ErrLimit)
	assert.Equal(t, []model.Notice{model.NoticeNear, model.NoticeStopped}, w.kinds())
	assert.True(t, w.notices[1].RunsOut.IsZero())
	assert.Equal(t, orchestrator.StatusLimit, w.state().Status)
	require.NoError(t, w.svc.MayReview(w.ctx, w.project), "one limit for all never stops a review")

	next := now.AddDate(0, 0, 1)
	w.clock = func() time.Time { return next }
	w.spends(25, 0)
	require.NoError(t, w.may(model.RoleOrchestrator))
	assert.Equal(t, model.NoticeNear, w.kinds()[2], "the next day is told of again")
}

// Neither the reviews nor the orchestrator use up the money of the other.
func TestBudget_ReviewsHaveTheirOwn(t *testing.T) {
	w, now := atNoon(t)
	today := model.NoticeDay(now)
	w.limits(30, new(20.0))
	w.spends(12, 19)
	require.NoError(t, w.svc.MayReview(w.ctx, w.project))
	assert.Equal(t, []model.Notice{model.NoticeReviewsNear}, w.kinds())
	w.set.ReviewsWarnedDay = today

	w.spends(12, 20.5)
	require.ErrorContains(t, w.svc.MayReview(w.ctx, w.project), "20.50 of 20.00 USD")
	w.set.ReviewsToldDay = today
	require.ErrorContains(t, w.svc.MayReview(w.ctx, w.project), "20.50 of 20.00 USD")
	assert.Equal(t, []model.Notice{model.NoticeReviewsNear, model.NoticeReviewsStopped}, w.kinds())
	require.NoError(t, w.may(model.RoleOrchestrator), "32.50 USD in all, 12 of them against its limit")
	require.NoError(t, w.may(model.RoleExecutor))
	assert.Equal(t, orchestrator.StatusWaiting, w.state().Status)

	// Both at once: each note says so.
	w.limits(11, new(20.0))
	w.set.ReviewsToldDay = ""
	require.ErrorIs(t, w.may(model.RoleExecutor), orchestrator.ErrLimit)
	assert.True(t, w.notices[len(w.notices)-1].OtherUsed)
	w.notices = w.notices[:2]

	// The reverse: the orchestrator is stopped, the reviews go on.
	w.limits(12, new(25.0))
	w.set.ReviewsWarnedDay = ""
	require.ErrorIs(t, w.may(model.RoleExecutor), orchestrator.ErrLimit)
	w.set.ToldDay, w.set.ReviewsWarnedDay = today, today // as stored
	require.NoError(t, w.svc.MayReview(w.ctx, w.project))
	assert.False(t, w.notices[2].OtherUsed)
	assert.Equal(t, []model.Notice{model.NoticeStopped, model.NoticeReviewsNear}, w.kinds()[2:], "both limits are other ones now")

	in := worldInput()
	in.DailyUSD = 40
	w.save(in)
	assert.Nil(t, w.saved().set.ReviewUSD)
	assert.Equal(t, []string{"daily limit 12 → 40 USD", "daily limit of reviews 25 USD → none of its own"}, w.saved().how.Change.What)
	w.limits(40, nil)
	require.NoError(t, w.svc.MayReview(w.ctx, w.project))

	w.set.On, w.set.ReviewUSD = false, new(1.0)
	require.NoError(t, w.svc.MayReview(w.ctx, w.project), "an orchestrator that is off limits nothing")
}

// A key lowers the limit of the reviews and never raises or makes one.
func TestBudget_AKeyOnlyLowersIt(t *testing.T) {
	w := newWorld(t)
	manage := func(p orchestrator.Patch) ([]string, error) { return w.svc.Manage(asKey(), w.project, &p) }
	w.limits(30, nil)
	_, err := manage(orchestrator.Patch{ReviewUSD: new(5.0)})
	require.ErrorIs(t, err, orchestrator.ErrSplit)
	w.limits(30, new(20.0))
	_, err = manage(orchestrator.Patch{ReviewUSD: new(20.5)})
	require.ErrorIs(t, err, orchestrator.ErrRaise)
	what, err := manage(orchestrator.Patch{ReviewUSD: new(15.0)})
	require.NoError(t, err)
	assert.Equal(t, []string{"daily limit of reviews 20 USD → 15 USD"}, what)
	w.set.ReviewUSD = new(15.0)
	what, err = manage(orchestrator.Patch{Executors: new(3)})
	require.NoError(t, err)
	assert.Equal(t, []string{"live executors 2 → 3"}, what)
	assert.InDelta(t, 15, *w.saved().set.ReviewUSD, 1e-9, "a change of something else keeps it")
	for _, bad := range []float64{0, -1, model.MaxDailyUSD + 1} {
		in := worldInput()
		in.ReviewUSD = &bad
		require.ErrorContains(t, w.svc.Save(w.ctx, w.project, in), "above 0")
	}
}

// The hand-over of a finished run waits for a review: none is started at the
// limit of the reviews, while the orchestrator is woken and hands out work.
func TestBudget_WakesAtTheLimitOfReviews(t *testing.T) {
	w := newWorld(t)
	r := w.runners()
	w.limits(30, new(20.0))
	w.set.WokenAt, w.set.WokenBy = w.now().Add(-time.Minute), model.EventOn
	w.spends(0, 21)
	require.Error(t, w.svc.MayReview(w.ctx, w.project))
	w.set.ReviewsToldDay = model.NoticeDay(w.now())
	w.wake()
	assert.Len(t, r.started, 1, "its own run started")
	require.NoError(t, w.may(model.RoleExecutor))
	assert.Equal(t, []model.Notice{model.NoticeReviewsStopped}, w.kinds())
}
