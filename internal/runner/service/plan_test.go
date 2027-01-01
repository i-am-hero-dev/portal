package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/runner/mocks"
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

// Pairing a runner is the point where the runner cap bites.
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

// openedSessions answers which sessions were opened by hand before.
func openedSessions(t *testing.T, sessions ...string) *mocks.RunStorage {
	t.Helper()
	m := mocks.NewRunStorage(t)
	m.EXPECT().OpenedByHand(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, _ bson.ObjectID, session string) (bool, error) {
			if session == "broken" {
				return false, errors.New("no database")
			}
			return slices.Contains(sessions, session), nil
		})
	return m
}

// Queuing an agent run spends the day's allowance; dummy test runs are free.
func TestRuns_SpendRun(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	r := &Runs{}
	r.SetEntitlements(planOf(t, model.PlanFree, 0)) // 20 runs a day
	for i := 0; i < 20; i++ {
		_, err := r.spendRun(ctx, &runnermodel.Run{Mode: runnermodel.ModeAuto})
		require.NoError(t, err, "run %d", i+1)
	}
	_, err := r.spendRun(ctx, &runnermodel.Run{Mode: runnermodel.ModeHandsOn})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allows 20 agent runs a day")
	_, err = r.spendRun(ctx, &runnermodel.Run{Mode: runnermodel.ModeTest})
	require.NoError(t, err, "test runs are free")
	r.cfg.Runs = openedSessions(t, "again")
	takeOver := func(session string) error {
		_, refused := r.spendRun(ctx, &runnermodel.Run{Mode: runnermodel.ModeHandsOn, TakeOver: true, ResumeSession: session})
		return refused
	}
	require.NoError(t, takeOver("first"), "the first take-over goes on with a run that was counted")
	require.ErrorContains(t, takeOver("again"), "allows 20 agent runs a day")
	require.ErrorContains(t, takeOver("broken"), "no database")

	demo := &Runs{}
	demo.SetEntitlements(planOf(t, model.PlanDemo, 0))
	_, err = demo.spendRun(ctx, &runnermodel.Run{Mode: runnermodel.ModeAuto})
	require.Error(t, err)
	_, err = (&Runs{}).spendRun(ctx, &runnermodel.Run{Mode: runnermodel.ModeAuto})
	require.NoError(t, err, "no plan wired: no limit")
}
