//go:build integration

package storage_test

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func (s *TaskStorageSuite) budget() *storage.ReviewBudgetStorage {
	b := storage.NewReviewBudgetStorage(s.ses)
	s.Require().NoError(b.EnsureIndexes(context.Background()))
	_, err := s.ses.Collection("prd_review_budget").DeleteMany(context.Background(), map[string]any{})
	s.Require().NoError(err)
	return b
}

// Parallel reservations never go past the limit: 60 workflows ask at once for
// a day that has 40 slots, exactly 40 get one, and the 41st is refused.
func (s *TaskStorageSuite) TestReviewBudget_SixtyParallelReservationsGiveExactlyForty() {
	b := s.budget()
	ctx := tenantCtx("tenant-a")
	day := utc.Now()
	var won atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 60; i++ {
		wg.Add(1)
		go func(holder string) {
			defer wg.Done()
			ok, err := b.Reserve(ctx, day, 40, holder)
			s.NoError(err)
			if ok {
				won.Add(1)
			}
		}("h" + strconv.Itoa(i))
	}
	wg.Wait()
	s.EqualValues(40, won.Load())
	ok, err := b.Reserve(ctx, day, 40, "h-late")
	s.Require().NoError(err)
	s.False(ok, "the 41st is refused")
}

// A holder has one slot: a retried reserve with the same id takes no second
// one, and a double release gives back one slot, not two.
func (s *TaskStorageSuite) TestReviewBudget_ARetriedHolderTakesOneSlotAndReleasesOnce() {
	b := s.budget()
	ctx := tenantCtx("tenant-a")
	day := utc.Now()

	for i := 0; i < 3; i++ {
		ok, err := b.Reserve(ctx, day, 2, "wf-1:g1")
		s.Require().NoError(err)
		s.True(ok, "reserve %d of the same holder", i+1)
	}
	ok, err := b.Reserve(ctx, day, 2, "wf-2:g1")
	s.Require().NoError(err)
	s.True(ok, "the second holder gets the second slot")
	ok, err = b.Reserve(ctx, day, 2, "wf-3:g1")
	s.Require().NoError(err)
	s.False(ok, "two slots, two holders: a third is refused")
	ok, err = b.Reserve(ctx, day, 2, "wf-1:g1")
	s.Require().NoError(err)
	s.True(ok, "a full day still answers yes to a holder that has its slot")

	s.Require().NoError(b.Release(ctx, day, "wf-1:g1"))
	s.Require().NoError(b.Release(ctx, day, "wf-1:g1"))
	ok, err = b.Reserve(ctx, day, 2, "wf-3:g1")
	s.Require().NoError(err)
	s.True(ok, "one slot came back")
	ok, err = b.Reserve(ctx, day, 2, "wf-4:g1")
	s.Require().NoError(err)
	s.False(ok, "the double release freed one slot, not two")
	ok, err = b.Reserve(ctx, day, 2, "wf-2:g1")
	s.Require().NoError(err)
	s.True(ok, "another holder's slot was not touched by the retried release")
}

// A slot given back can be taken again, and the lists of another tenant and
// another day are separate.
func (s *TaskStorageSuite) TestReviewBudget_ReleaseTenantsAndDaysAreSeparate() {
	b := s.budget()
	a, other := tenantCtx("tenant-a"), tenantCtx("tenant-b")
	day := utc.Now()

	ok, err := b.Reserve(a, day, 1, "h1")
	s.Require().NoError(err)
	s.True(ok)
	ok, err = b.Reserve(a, day, 1, "h2")
	s.Require().NoError(err)
	s.False(ok)
	ok, err = b.Reserve(other, day, 1, "h2")
	s.Require().NoError(err)
	s.True(ok, "another tenant has its own day")
	ok, err = b.Reserve(a, day.Add(-24*time.Hour), 1, "h2")
	s.Require().NoError(err)
	s.True(ok, "another day has its own list")

	s.Require().NoError(b.Release(a, day, "h1"))
	ok, err = b.Reserve(a, day, 1, "h2")
	s.Require().NoError(err)
	s.True(ok, "a released slot is available again")
	s.Require().NoError(b.Release(other, day, "h-unknown"), "releasing a holder that has nothing is not an error")
}

func (s *TaskStorageSuite) TestReviewBudget_NoTenantOrHolderIsRefused() {
	b := s.budget()
	_, err := b.Reserve(context.Background(), utc.Now(), 40, "h")
	s.Equal(401, errx.HTTPStatus(err))
	s.Equal(401, errx.HTTPStatus(b.Release(context.Background(), utc.Now(), "h")))
	_, err = b.Reserve(tenantCtx("tenant-a"), utc.Now(), 40, "")
	s.Equal(422, errx.HTTPStatus(err))
}
