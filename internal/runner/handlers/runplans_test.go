package handlers_test

import (
	"context"
	"sync/atomic"
	"testing"

	"iamhero.dev/internal/entitlements"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/errx"
)

// countPlan allows every agent run and counts those not given back.
type countPlan struct {
	store *svcmocks.RunAllowance
	spent atomic.Int32
}

func newCountPlan(t *testing.T) *countPlan {
	t.Helper()
	p := &countPlan{store: svcmocks.NewRunAllowance(t)}
	p.store.EXPECT().Reserve(anything, entitlements.QuotaAgentRuns).
		RunAndReturn(func(context.Context, entitlements.Quota) (func(context.Context), error) {
			p.spent.Add(1)
			return func(context.Context) { p.spent.Add(-1) }, nil
		}).Maybe()
	return p
}

// anyNumber never runs out.
func anyNumber(t *testing.T) *svcmocks.RunAllowance {
	t.Helper()
	return newCountPlan(t).store
}

// usedUp is a plan without a run left today.
func usedUp(t *testing.T) *svcmocks.RunAllowance {
	t.Helper()
	m := svcmocks.NewRunAllowance(t)
	m.EXPECT().Reserve(anything, entitlements.QuotaAgentRuns).
		Return(nil, errx.Forbidden("your free plan allows 20 agent runs a day (UTC): try again tomorrow or upgrade")).Maybe()
	return m
}

// lastSlot allows one run a day. The first caller waits inside until open.
type lastSlot struct {
	store         *svcmocks.RunAllowance
	calls, spent  atomic.Int32
	entered, open chan struct{}
}

func newLastSlot(t *testing.T) *lastSlot {
	t.Helper()
	p := &lastSlot{store: svcmocks.NewRunAllowance(t), entered: make(chan struct{}), open: make(chan struct{})}
	p.store.EXPECT().Reserve(anything, entitlements.QuotaAgentRuns).
		RunAndReturn(func(context.Context, entitlements.Quota) (func(context.Context), error) {
			if p.calls.Add(1) == 1 {
				close(p.entered)
				<-p.open
			}
			if p.spent.Add(1) > 1 {
				p.spent.Add(-1)
				return func(context.Context) {}, errx.Forbidden("no agent runs left today")
			}
			return func(context.Context) { p.spent.Add(-1) }, nil
		})
	return p
}
