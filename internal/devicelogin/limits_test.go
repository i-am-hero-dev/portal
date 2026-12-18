package devicelogin

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFindByCode_RateLimitedPerIPAndPerCode(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	_, req, err := svc.Start(ctx, chromeMac, homeIP)
	require.NoError(t, err)

	id, err := svc.FindByCode(ctx, "198.51.100.1", FormatUserCode(req.UserCode))
	require.NoError(t, err, "a correct code works (and counts as one try)")
	require.Equal(t, req.LookupID, id)

	for i := range 4 {
		_, err = svc.FindByCode(ctx, "198.51.100.1", "AAAA-AAAA")
		require.ErrorIs(t, err, ErrNotFound, "try %d", i)
	}
	_, err = svc.FindByCode(ctx, "198.51.100.1", FormatUserCode(req.UserCode))
	require.ErrorIs(t, err, ErrRateLimited, "the sixth try from one address is refused even with the right code")

	// A different address is not blocked by the first one...
	_, err = svc.FindByCode(ctx, "198.51.100.2", FormatUserCode(req.UserCode))
	require.NoError(t, err)
}

func TestFindByCode_PerCodeLimit(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	for i := range 5 {
		_, err := svc.FindByCode(ctx, "198.51.100."+string(rune('1'+i)), "BBBB-BBBB")
		require.ErrorIs(t, err, ErrNotFound)
	}
	_, err := svc.FindByCode(ctx, "198.51.100.99", "BBBB-BBBB")
	require.ErrorIs(t, err, ErrRateLimited, "the same code from many addresses is capped too")
}

func TestPending_LookupRateLimit(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	var err error
	for range lookupLimit {
		_, err = svc.Pending(ctx, homeIP, "00000000000000000000000000000000")
		require.ErrorIs(t, err, ErrNotFound)
	}
	_, err = svc.Pending(ctx, homeIP, "00000000000000000000000000000000")
	require.ErrorIs(t, err, ErrRateLimited)
}

func TestStart_RateLimitPerIP(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	for range startLimit {
		_, _, err := svc.Start(ctx, chromeMac, homeIP)
		require.NoError(t, err)
	}
	_, _, err := svc.Start(ctx, chromeMac, homeIP)
	require.ErrorIs(t, err, ErrRateLimited)
}

func TestRateLimitWindowResets(t *testing.T) {
	svc, mr := newTestService(t)
	ctx := context.Background()
	for range codeLimit {
		_, _ = svc.FindByCode(ctx, homeIP, "CCCC-CCCC")
	}
	_, err := svc.FindByCode(ctx, homeIP, "DDDD-DDDD")
	require.ErrorIs(t, err, ErrRateLimited)
	mr.FastForward(codeWindow + time.Second)
	_, err = svc.FindByCode(ctx, homeIP, "DDDD-DDDD")
	require.ErrorIs(t, err, ErrNotFound)
}
