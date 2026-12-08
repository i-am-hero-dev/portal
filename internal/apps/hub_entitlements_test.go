package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/tenant"
)

func entsFor(t *testing.T, p model.Plan) *entitlements.Service {
	t.Helper()
	e, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(p), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	return e
}

type fakeStarter struct{ calls int }

func (f *fakeStarter) Start(context.Context, string, string, bool) (passed, failed int, err error) {
	f.calls++
	return 1, 0, nil
}

// Each start of the @prod checks (on demand or on review) spends the day's
// allowance, for the tenant named in the call.
func TestQuotaProdChecks_Start(t *testing.T) {
	inner := &fakeStarter{}
	q := quotaProdChecks{inner: inner, ents: entsFor(t, model.PlanDemo)} // 3 a day
	for i := 0; i < 3; i++ {
		_, _, err := q.Start(context.Background(), "u1", "task", false)
		require.NoError(t, err)
	}
	_, _, err := q.Start(context.Background(), "u1", "task", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allows 3 production checks a day")
	assert.Equal(t, 3, inner.calls, "a refused start never reaches the workflow")

	_, _, err = q.Start(context.Background(), "u2", "task", false)
	require.NoError(t, err, "another tenant has its own allowance")

	owner := quotaProdChecks{inner: inner, ents: entsFor(t, model.PlanOwner)}
	for i := 0; i < 50; i++ {
		_, _, err = owner.Start(context.Background(), "u1", "task", false)
		require.NoError(t, err)
	}
}

type fakeTier struct{ ok bool }

func (f fakeTier) CanUsePlanning(context.Context) (bool, error) { return f.ok, nil }

// A planning run is one AI call; a tier that forbids planning is not charged.
func TestQuotaPlanning_CanUsePlanning(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	q := quotaPlanning{inner: fakeTier{ok: true}, ents: entsFor(t, model.PlanDemo)} // 20 AI calls a day
	for i := 0; i < 20; i++ {
		ok, err := q.CanUsePlanning(ctx)
		require.NoError(t, err)
		require.True(t, ok)
	}
	ok, err := q.CanUsePlanning(ctx)
	require.Error(t, err)
	assert.False(t, ok)
	assert.Contains(t, err.Error(), "allows 20 AI calls a day")

	denied := quotaPlanning{inner: fakeTier{ok: false}, ents: entsFor(t, model.PlanDemo)}
	ok, err = denied.CanUsePlanning(ctx)
	require.NoError(t, err)
	assert.False(t, ok)
}
