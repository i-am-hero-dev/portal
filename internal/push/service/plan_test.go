package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func planChecker(t *testing.T, p model.Plan) *entitlements.Service {
	t.Helper()
	c, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(p), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	return c
}

// Push is a plan feature: demo has none, owner and free do.
func TestService_Subscribe_PlanGate(t *testing.T) {
	tests := []struct {
		name    string
		plan    model.Plan
		allowed bool
	}{
		{"owner may subscribe", model.PlanOwner, true},
		{"free may subscribe", model.PlanFree, true},
		{"demo is refused", model.PlanDemo, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := tenant.Set(context.Background(), "u1")
			svc, store, _ := newSvc(t, true)
			svc.SetEntitlements(planChecker(t, tt.plan))
			_, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
			if tt.allowed {
				require.NoError(t, err)
				return
			}
			var e *errx.Error
			require.ErrorAs(t, err, &e)
			assert.Equal(t, errx.KindForbidden, e.Kind())
			assert.Contains(t, err.Error(), "does not include push notifications")
			assert.Zero(t, store.Count(), "a refused subscription stores nothing")
		})
	}
}
