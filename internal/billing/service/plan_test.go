package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/billing/service"
	"iamhero.dev/pkg/tenant"
)

func newPlanSvc(t *testing.T, st *mockStorage) *service.BillingService {
	t.Helper()
	svc, err := service.New(service.Config{
		Storage: st, ProjectStorage: &mockProjectStorage{}, Logger: zap.NewNop(), Publisher: &mockPublisher{}, Owners: &owners{},
	})
	require.NoError(t, err)
	return svc
}

func TestPlanOf_NewAccountsAreFree(t *testing.T) {
	tests := []struct {
		name string
		sub  *model.Subscription
		want model.Plan
	}{
		{"no subscription record (new account)", nil, model.PlanFree},
		{"record without a plan (new account)", &model.Subscription{Tier: model.TierFree}, model.PlanFree},
		{"explicit demo", &model.Subscription{Plan: model.PlanDemo}, model.PlanDemo},
		{"explicit free", &model.Subscription{Plan: model.PlanFree}, model.PlanFree},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &mockStorage{sub: tt.sub}
			got, err := newPlanSvc(t, st).PlanOf(context.Background(), "t1")
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			if tt.sub == nil {
				assert.Nil(t, st.sub, "looking up a plan must not create a subscription")
			}
		})
	}
}

func TestSetPlan(t *testing.T) {
	st := &mockStorage{}
	svc := newPlanSvc(t, st)
	ctx := tenant.Set(context.Background(), "t1")

	sub, err := svc.SetPlan(ctx, model.PlanDemo)
	require.NoError(t, err)
	assert.Equal(t, model.PlanDemo, sub.Plan)
	got, err := svc.PlanOf(context.Background(), "t1")
	require.NoError(t, err)
	assert.Equal(t, model.PlanDemo, got)

	_, err = svc.SetPlan(ctx, model.Plan("gold"))
	assert.ErrorIs(t, err, billing.ErrInvalidPlan)
}
