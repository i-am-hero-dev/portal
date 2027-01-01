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
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// byTenant keeps one subscription per tenant.
type byTenant struct {
	mockStorage
	subs map[string]*model.Subscription
}

func (b *byTenant) FindByTenant(ctx context.Context) (*model.Subscription, error) {
	if sub := b.subs[tenant.Get(ctx)]; sub != nil {
		return sub, nil
	}
	return nil, billing.ErrSubscriptionNotFound
}

func (b *byTenant) Create(_ context.Context, sub *model.Subscription) error {
	b.subs[sub.TenantID] = sub
	return nil
}

func (b *byTenant) Update(ctx context.Context, sub *model.Subscription) error {
	b.subs[tenant.Get(ctx)] = sub
	return nil
}

type owners struct {
	of    map[string]string
	calls int
}

func (o *owners) OwnerOf(_ context.Context, id string) (string, error) {
	o.calls++
	if who := o.of[id]; who != "" {
		return who, nil
	}
	return id, nil
}

func (o *owners) OwnedBy(_ context.Context, userID string) ([]string, error) {
	out := []string{userID}
	for id, who := range o.of {
		if who == userID {
			out = append(out, id)
		}
	}
	return out, nil
}

// The payer of every tenant is its owner, with all the tenants on that plan.
func TestPayer_IsTheOwnerWithAllTheirTenants(t *testing.T) {
	reg := &owners{of: map[string]string{"team": "alice", "family": "alice", "other": "carol"}}
	svc, err := service.New(service.Config{Storage: &mockStorage{}, ProjectStorage: &mockProjectStorage{}, Logger: zap.NewNop(), Publisher: &mockPublisher{}, Owners: reg})
	require.NoError(t, err)
	for _, id := range []string{"team", "family", "alice"} {
		who, ids, err := svc.Payer(actor.WithOwner(tenant.Set(context.Background(), id), "bob"), id)
		require.NoError(t, err)
		assert.Equal(t, "alice", who)
		assert.ElementsMatch(t, []string{"alice", "team", "family"}, ids)
	}
}

// A shared tenant is on its owner's plan, gets no subscription of its own, and
// nobody changes the owner's plan from inside it.
func TestSharedTenant_IsOnItsOwnersPlan(t *testing.T) {
	st := &byTenant{subs: map[string]*model.Subscription{"alice": {TenantID: "alice", Tier: model.TierPro, Plan: model.PlanOwner}}}
	reg := &owners{of: map[string]string{"team": "alice"}}
	svc, err := service.New(service.Config{Storage: st, ProjectStorage: &mockProjectStorage{}, Logger: zap.NewNop(), Publisher: &mockPublisher{}, Owners: reg})
	require.NoError(t, err)
	bob := actor.WithOwner(tenant.Set(context.Background(), "team"), "bob")

	plan, err := svc.PlanOf(bob, "team")
	require.NoError(t, err)
	assert.Equal(t, model.PlanOwner, plan)
	sub, err := svc.GetSubscription(bob)
	require.NoError(t, err)
	assert.Equal(t, model.TierPro, sub.Tier)
	assert.NotContains(t, st.subs, "team")

	_, err = svc.SetPlan(bob, model.PlanFree)
	require.ErrorIs(t, err, billing.ErrNotOwnPlan)
	_, err = svc.ChangeTier(bob, model.TierFree)
	require.ErrorIs(t, err, billing.ErrNotOwnPlan)
	assert.Equal(t, model.PlanOwner, st.subs["alice"].Plan)

	// Bob's own plan is still his, and in his own tenant nothing is looked up.
	reg.calls = 0
	plan, err = svc.PlanOf(bob, "bob")
	require.NoError(t, err)
	assert.Equal(t, model.PlanFree, plan)
	assert.Zero(t, reg.calls)
}
