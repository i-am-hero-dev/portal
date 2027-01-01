//go:build integration

package webhook_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/inbox"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/thought"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/internal/webhook/mocks"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/tenant"
)

const testKey = "0123456789abcdef0123456789abcdef"

func newMockService(t *testing.T, thoughts thought.Service) (*webhook.Service, *mocks.Store) {
	t.Helper()
	store := mocks.NewStore(t)
	in, err := inbox.New(thoughts, taskmocks.NewService(t), zap.NewNop())
	require.NoError(t, err)
	keys, err := crypto.NewKeyring("k1", []byte(testKey), nil)
	require.NoError(t, err)
	svc, err := webhook.New(store, keys, in, zap.NewNop())
	require.NoError(t, err)
	return svc, store
}

// ofTenant matches the context of a call made for that tenant.
func ofTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}

// createSub creates a subscription and returns what the service gave the store to insert.
func createSub(ctx context.Context, t *testing.T, svc *webhook.Service, store *mocks.Store, name, event string) (*webhook.Subscription, string) {
	t.Helper()
	store.EXPECT().ListSubscriptions(ofTenant("u1")).Return(nil, nil).Once()
	store.EXPECT().CreateSubscription(ofTenant("u1"), mock.MatchedBy(func(s *webhook.Subscription) bool {
		return s.Name == name && s.TenantID == "u1" && s.Enabled
	})).Return(nil).Once()
	sub, secret, err := svc.CreateSubscription(ctx, name, "https://hooks.example.com/"+name, []string{event})
	require.NoError(t, err)
	return sub, secret
}

// createHook creates an inbound hook and returns what the service gave the store to insert.
func createHook(t *testing.T, svc *webhook.Service, store *mocks.Store) (hook *webhook.InboundHook, token, secret string) {
	t.Helper()
	store.EXPECT().ListHooks(ofTenant("u1")).Return(nil, nil).Once()
	store.EXPECT().CreateHook(ofTenant("u1"), mock.Anything).Return(nil).Once()
	hook, token, secret, err := svc.CreateHook(tenant.Set(context.Background(), "u1"), "forms")
	require.NoError(t, err)
	require.Equal(t, webhook.HashToken(token), hook.TokenHash, "only the hash is stored")
	return hook, token, secret
}
