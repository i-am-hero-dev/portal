package entitlements_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// System work has no tenant in its context; no plan applies to it.
func TestService_NoTenant_IsNotLimited(t *testing.T) {
	svc := newSvc(t, model.PlanDemo, nil, 0)
	ctx := context.Background()
	require.NoError(t, svc.Require(ctx, entitlements.FeatureAPITokens))
	require.NoError(t, svc.CheckCount(ctx, entitlements.ResourceRunners))
	require.NoError(t, svc.Spend(ctx, entitlements.QuotaLLMCalls))
	require.NoError(t, svc.CheckStorage(ctx, 1<<40))
}

type brokenCounters struct{}

func (brokenCounters) Incr(context.Context, string, time.Duration) (int64, error) {
	return 0, errors.New("redis down")
}
func (brokenCounters) Decr(context.Context, string) error         { return errors.New("redis down") }
func (brokenCounters) Get(context.Context, string) (int64, error) { return 0, errors.New("redis down") }

func TestService_Spend_RedisDownAllows(t *testing.T) {
	svc, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(model.PlanFree), Counters: brokenCounters{}, Logger: zap.NewNop()})
	require.NoError(t, err)
	require.NoError(t, svc.Spend(ctxOf("t1"), entitlements.QuotaLLMCalls))
}

// The demo is open to anonymous visitors: a counter outage must not turn its
// caps off (HERO-265).
func TestService_Spend_RedisDownRefusesDemo(t *testing.T) {
	svc, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(model.PlanDemo), Counters: brokenCounters{}, Logger: zap.NewNop()})
	require.NoError(t, err)
	require.Error(t, svc.Spend(ctxOf("t1"), entitlements.QuotaLLMCalls))
}

// A use that came to nothing is given back once, to the day it was counted on.
func TestService_Reserve_GivesBackOnceToItsOwnDay(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 59, 59, 0, time.UTC)
	counters := entitlements.NewMemoryCounters()
	svc, err := entitlements.New(entitlements.Config{
		Plans: entitlements.StaticPlan(model.PlanFree), Counters: counters, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	svc.SetNow(func() time.Time { return now })
	ctx := ctxOf("t1")
	require.NoError(t, svc.Spend(ctx, entitlements.QuotaLLMCalls))
	giveBack, err := svc.Reserve(ctx, entitlements.QuotaLLMCalls)
	require.NoError(t, err)
	first := svc.CounterKey("t1", entitlements.QuotaLLMCalls)
	now = now.Add(time.Minute)
	giveBack(ctx)
	giveBack(ctx)
	n, err := counters.Get(ctx, first)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	n, err = counters.Get(ctx, svc.CounterKey("t1", entitlements.QuotaLLMCalls))
	require.NoError(t, err)
	require.Zero(t, n)
}
