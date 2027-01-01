package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	agentmocks "iamhero.dev/internal/agent/mocks"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/task/prodcheck"
	prodmocks "iamhero.dev/internal/task/prodcheck/mocks"
	"iamhero.dev/pkg/tenant"
)

func entsFor(t *testing.T, p model.Plan) *entitlements.Service {
	t.Helper()
	e, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(p), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	return e
}

// starter drives the mock of the checks' workflow: it counts the starts and says what it finds.
type starter struct {
	runs  *prodmocks.Runs
	calls int
	going bool // a run of the task has not ended yet
	err   error
}

func newStarter(t *testing.T) *starter {
	t.Helper()
	f := &starter{runs: prodmocks.NewRuns(t)}
	f.runs.EXPECT().Begin(mock.Anything, mock.MatchedBy(func(tid string) bool { return tid == "u1" || tid == "u2" }), "task").
		RunAndReturn(func(context.Context, string, string) (string, bool, error) {
			f.calls++
			return "test-execution", !f.going && f.err == nil, f.err
		})
	f.runs.EXPECT().Going(mock.Anything, "task").RunAndReturn(func(context.Context, string) (string, error) {
		if f.going {
			return "test-execution", f.err
		}
		return "", f.err
	}).Maybe() // asked only when the allowance is used up
	return f
}

// Each start of the @prod checks (on demand or on review) spends the day's
// allowance, for the tenant named in the call.
func TestCountedProdChecks_Start(t *testing.T) {
	inner := newStarter(t)
	q := prodcheck.Counted{Inner: inner.runs, Plan: entsFor(t, model.PlanDemo)} // 3 a day
	for i := 0; i < 3; i++ {
		_, err := q.Start(context.Background(), "u1", "task")
		require.NoError(t, err)
	}
	_, err := q.Start(context.Background(), "u1", "task")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allows 3 production checks a day")
	assert.Equal(t, 3, inner.calls, "a refused start never reaches the workflow")

	_, err = q.Start(context.Background(), "u2", "task")
	require.NoError(t, err, "another tenant has its own allowance")

	owner := prodcheck.Counted{Inner: inner.runs, Plan: entsFor(t, model.PlanOwner)}
	for i := 0; i < 50; i++ {
		_, err = owner.Start(context.Background(), "u1", "task")
		require.NoError(t, err)
	}
}

// The deploy marker and the look after the last merge ask for the same checks: the
// second one joins the run that goes and costs nothing, and neither does a failed start.
func TestCountedProdChecks_OncePerRun(t *testing.T) {
	inner := newStarter(t)
	q := prodcheck.Counted{Inner: inner.runs, Plan: entsFor(t, model.PlanDemo)} // 3 a day
	start := func() error {
		_, err := q.Start(context.Background(), "u1", "task")
		return err
	}
	require.NoError(t, start())
	inner.going = true
	for range 10 {
		require.NoError(t, start(), "joins the run")
	}
	inner.going, inner.err = false, errors.New("no temporal")
	for range 10 {
		require.ErrorIs(t, start(), inner.err)
	}
	inner.err = nil
	require.NoError(t, start(), "tried again")
	require.NoError(t, start())

	inner.going = true // the run that took the last check of the day
	id, err := q.Start(context.Background(), "u1", "task")
	require.NoError(t, err)
	assert.Equal(t, "test-execution", id)
	inner.err = errors.New("no temporal")
	require.ErrorContains(t, start(), "allows 3 production checks a day", "the look for it failed")
	inner.going, inner.err = false, nil
	require.ErrorContains(t, start(), "allows 3 production checks a day")
}

// A planning run is one AI call; a tier that forbids planning is not charged.
func TestQuotaPlanning_CanUsePlanning(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	tier := func(ok bool) *agentmocks.TierChecker {
		m := agentmocks.NewTierChecker(t)
		m.EXPECT().CanUsePlanning(inTenant("u1")).Return(ok, nil)
		return m
	}
	q := quotaPlanning{inner: tier(true), ents: entsFor(t, model.PlanDemo)} // 20 AI calls a day
	for i := 0; i < 20; i++ {
		ok, err := q.CanUsePlanning(ctx)
		require.NoError(t, err)
		require.True(t, ok)
	}
	ok, err := q.CanUsePlanning(ctx)
	require.Error(t, err)
	assert.False(t, ok)
	assert.Contains(t, err.Error(), "allows 20 AI calls a day")

	denied := quotaPlanning{inner: tier(false), ents: entsFor(t, model.PlanDemo)}
	ok, err = denied.CanUsePlanning(ctx)
	require.NoError(t, err)
	assert.False(t, ok)
}
