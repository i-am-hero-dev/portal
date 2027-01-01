//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	entmocks "iamhero.dev/internal/entitlements/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// newQuota is a plan with a fixed storage cap that measures usage with the
// service itself, like the hub wiring does.
func newQuota(t *testing.T, svc *bench, capBytes int64) *entmocks.Checker {
	t.Helper()
	q := entmocks.NewChecker(t)
	q.EXPECT().Require(mock.Anything, mock.Anything).Return(nil).Maybe()
	q.EXPECT().CheckCount(mock.Anything, mock.Anything).Return(nil).Maybe()
	q.EXPECT().Spend(mock.Anything, mock.Anything).Return(nil).Maybe()
	q.EXPECT().CheckStorage(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, add int64) error {
		used, err := svc.StorageUsed(ctx, []string{tenant.MustGet(ctx)})
		if err != nil {
			return err
		}
		if used+add > capBytes {
			return errx.Forbidden("your plan allows too little")
		}
		return nil
	}).Maybe()
	return q
}

// newLimiter allows limit calls per key and says how long to wait after; seen counts them.
func newLimiter(t *testing.T, limit int) (*entmocks.RateLimiter, map[string]int) {
	t.Helper()
	seen := map[string]int{}
	l := entmocks.NewRateLimiter(t)
	l.EXPECT().Allow(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, key string, _ int, _ time.Duration) (bool, time.Duration, error) {
			seen[key]++
			if seen[key] > limit {
				return false, 7 * time.Minute, nil
			}
			return true, 0, nil
		}).Maybe()
	return l, seen
}
