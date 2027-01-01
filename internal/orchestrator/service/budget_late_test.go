package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	runnermodel "iamhero.dev/internal/runner/model"
)

// readsDay is the service with a read of a day that calls read once its answer is taken.
func (w *world) readsDay(read func()) *service.Service {
	facts := mocks.NewRunFacts(w.t)
	facts.EXPECT().Day(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID, []model.Run, []*runnermodel.Run, time.Time, time.Time) (*model.Day, error) {
			out := w.day
			read()
			return &out, nil
		}).Maybe()
	w.runFacts(facts) // the other reads answer as before
	cfg := *w.cfg
	cfg.Facts = facts
	out, err := service.New(&cfg)
	require.NoError(w.t, err)
	return out
}

// The owner changes the limit while a look has the old one: nothing is told of that,
// and the new limit has its own notices.
func TestBudget_AnOldLookTellsNothing(t *testing.T) {
	w := newWorld(t)
	w.limits(30, nil)
	w.spends(31, 0)
	old := w.readsDay(func() {
		w.set.DailyUSD, w.set.LimitSince = 31, map[model.Notice]time.Time{model.NoticeStopped: w.now()}
	})
	require.ErrorIs(t, old.MayRun(w.ctx, w.project), orchestrator.ErrLimit)
	assert.Empty(t, w.notices)
	require.ErrorIs(t, w.svc.MayRun(w.ctx, w.project), orchestrator.ErrLimit)
	require.Equal(t, []model.Notice{model.NoticeStopped}, w.kinds())
	assert.InDelta(t, 31, w.notices[0].LimitUSD, 1e-9)
}

// Midnight passes while the spending of the day before is read: nothing is
// refused or told for it, and the new day still has its own notice.
func TestBudget_ADayThatEndsDuringTheRead(t *testing.T) {
	w, now := atNoon(t)
	w.limits(30, new(20.0))
	w.spends(0, 25)
	midnight := now.Truncate(24*time.Hour).AddDate(0, 0, 1)
	clock, reads := midnight.Add(-time.Second), 0
	w.clock = func() time.Time { return clock }
	w.svc = w.readsDay(func() {
		if reads++; reads == 1 {
			clock = midnight.Add(time.Second)
			w.spends(0, 0) // the new day
		}
	})
	require.NoError(t, w.svc.MayReview(w.ctx, w.project))
	assert.Equal(t, 2, reads, "read again for the new day")
	assert.Empty(t, w.notices)

	w.spends(0, 21)
	require.Error(t, w.svc.MayReview(w.ctx, w.project))
	assert.Equal(t, []model.Notice{model.NoticeReviewsStopped}, w.kinds())
}

// atLimit is a project at its limit at noon, where nothing happens.
func atLimit(t *testing.T) (*world, *runners) {
	w := newWorld(t)
	r := w.runners()
	w.skip = noon().Sub(w.now())
	w.limits(5, nil)
	w.spends(6, 0)
	return w, r
}

// The last review of the day reaches the limit while the next look is at midnight.
// The look that its price asks for tells of it, also in a pause.
func TestBudget_TheLastReviewOfTheDay(t *testing.T) {
	for name, paused := range map[string]bool{"the work is stopped": false, "the orchestrator is paused": true} {
		t.Run(name, func(t *testing.T) {
			w, _ := atLimit(t)
			w.skip += 11*time.Hour + 55*time.Minute
			midnight := noon().Add(12 * time.Hour)
			w.limits(5, new(20.0))
			w.set.ToldDay, w.set.Paused = model.NoticeDay(w.now()), paused
			next := w.wake()
			if paused {
				assert.True(t, next.Over)
			} else {
				assert.WithinDuration(t, midnight, next.At, time.Second)
			}
			w.notices = nil
			w.spends(6, 18) // under the limit, but near
			w.wake()
			require.Equal(t, []model.Notice{model.NoticeReviewsNear}, w.kinds())
			w.set.ReviewsWarnedDay = model.NoticeDay(w.now())

			w.skip += 2 * time.Minute // 23:57
			w.spends(6, 20.5)
			of, ours, err := w.svc.RunEnded(w.ctx, bson.NewObjectID())
			require.NoError(t, err)
			assert.True(t, ours)
			assert.Equal(t, w.project, of)

			w.wake() // what both have the workflow do
			assert.Equal(t, []model.Notice{model.NoticeReviewsNear, model.NoticeReviewsStopped}, w.kinds())
			require.True(t, w.now().Before(midnight))
		})
	}
}

// The reviews go on after the work stopped: the heartbeat sees them reach their
// limit, also when no review asks and no nudge arrives.
func TestBudget_TheReviewsAreLookedAtWhileTheWorkIsStopped(t *testing.T) {
	w, r := atLimit(t)
	w.limits(5, new(20.0))
	w.wake()
	assert.Equal(t, []model.Notice{model.NoticeStopped}, w.kinds())
	w.set.ToldDay = model.NoticeDay(w.now())
	w.spends(6, 20.5)
	w.skip += time.Hour
	next := w.wake()
	assert.WithinDuration(t, w.now().Add(time.Hour), next.At, 10*time.Second)
	assert.Empty(t, r.started, "no run starts at the limit")
	assert.Equal(t, []model.Notice{model.NoticeStopped, model.NoticeReviewsStopped}, w.kinds())
}
