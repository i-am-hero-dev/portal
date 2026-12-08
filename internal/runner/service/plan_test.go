package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

func planOf(t *testing.T, p model.Plan, runners int64) *entitlements.Service {
	t.Helper()
	ents, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(p), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	ents.SetCounter(entitlements.ResourceRunners, func(context.Context) (int64, error) { return runners, nil })
	return ents
}

// Pairing a runner is the point where the runner cap bites (HERO-260).
func TestService_CheckRunnerPlan(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	tests := []struct {
		name    string
		plan    model.Plan
		held    int64
		refused string
	}{
		{"owner: unlimited", model.PlanOwner, 40, ""},
		{"free: under the cap", model.PlanFree, 2, ""},
		{"free: at the cap", model.PlanFree, 3, "your free plan allows 3 runners: remove one or upgrade"},
		{"demo: none allowed", model.PlanDemo, 0, "does not include runners"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{}
			s.SetEntitlements(planOf(t, tt.plan, tt.held))
			err := s.checkRunnerPlan(ctx)
			if tt.refused == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.refused)
		})
	}
	require.NoError(t, (&Service{}).checkRunnerPlan(ctx), "no plan wired: no limit")
}

// Queuing an agent run spends the day's allowance; dummy test runs are free.
func TestRuns_SpendRun(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	r := &Runs{}
	r.SetEntitlements(planOf(t, model.PlanFree, 0)) // 20 runs a day
	for i := 0; i < 20; i++ {
		require.NoError(t, r.spendRun(ctx, runnermodel.ModeAuto), "run %d", i+1)
	}
	err := r.spendRun(ctx, runnermodel.ModeHandsOn)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allows 20 agent runs a day")
	require.NoError(t, r.spendRun(ctx, runnermodel.ModeTest), "test runs are free")

	demo := &Runs{}
	demo.SetEntitlements(planOf(t, model.PlanDemo, 0))
	require.Error(t, demo.spendRun(ctx, runnermodel.ModeAuto))
	require.NoError(t, (&Runs{}).spendRun(ctx, runnermodel.ModeAuto), "no plan wired: no limit")
}
