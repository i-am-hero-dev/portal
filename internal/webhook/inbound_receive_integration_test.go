//go:build integration

package webhook_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/thought"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestReceive_CapturesIntoOwnersInbox(t *testing.T) {
	thoughts := thoughtmocks.NewService(t)
	thoughts.EXPECT().Create(mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "u1" }),
		mock.MatchedBy(func(in *thought.CreateInput) bool {
			return in.Content == "Bug\ncrash" && in.Source == thoughtmodel.SourceWebhook
		}),
	).Return(&thoughtmodel.Thought{}, nil)
	svc, store := newMockService(t, thoughts)
	hook, token, secret := createHook(t, svc, store)
	body := []byte(`{"title":"Bug","body":"crash"}`)

	// Only the timestamped scheme is accepted.
	ts := strconv.FormatInt(utc.Now().Unix(), 10)
	store.EXPECT().HookByTokenHash(mock.Anything, webhook.HashToken(token)).Return(hook, nil).Once()
	store.EXPECT().TouchHook(mock.Anything, hook.ID, mock.MatchedBy(func(at time.Time) bool { return !at.IsZero() })).Return(nil).Once()
	require.NoError(t, svc.Receive(context.Background(), token, body, "application/json", webhook.SignTimestamped(secret, ts, body), ts))
	store.EXPECT().HookByTokenHash(mock.Anything, webhook.HashToken("ihk_wrong")).Return(nil, webhook.ErrNotFound).Once()
	require.ErrorIs(t, svc.Receive(context.Background(), "ihk_wrong", []byte("x"), "text/plain", "", ""), webhook.ErrBadHook)
	require.ErrorIs(t, svc.Receive(context.Background(), "nope", []byte("x"), "text/plain", "", ""), webhook.ErrBadHook)
}

// An unsigned, wrongly signed or tampered post must create nothing: the
// thoughts mock has no expectations, so any Create call fails the test.
func TestReceive_RejectsBadSignature(t *testing.T) {
	svc, store := newMockService(t, thoughtmocks.NewService(t))
	hook, token, secret := createHook(t, svc, store)
	store.EXPECT().HookByTokenHash(mock.Anything, webhook.HashToken(token)).Return(hook, nil).Times(4)
	body := []byte("buy milk")

	ts := strconv.FormatInt(utc.Now().Unix(), 10)
	for name, sig := range map[string]string{
		"missing":       "",
		"wrong secret":  webhook.SignTimestamped("whsec_other", ts, body),
		"tampered body": webhook.SignTimestamped(secret, ts, []byte("buy beer")),
		"garbage":       "sha256=zz",
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, svc.Receive(context.Background(), token, body, "text/plain", sig, ts), webhook.ErrBadSignature)
		})
	}
}

// Hooks created before signing existed have no secret and reject every post.
func TestReceive_LegacyHookWithoutSecretRejected(t *testing.T) {
	svc, store := newMockService(t, thoughtmocks.NewService(t))
	token := "ihk_legacy"
	legacy := &webhook.InboundHook{TenantID: "u1", Name: "old", TokenHash: webhook.HashToken(token)}
	store.EXPECT().HookByTokenHash(mock.Anything, webhook.HashToken(token)).Return(legacy, nil).Once()

	require.ErrorIs(t, svc.Receive(context.Background(), token, []byte("x"), "text/plain", webhook.Sign("", []byte("x")), ""), webhook.ErrBadSignature)
}
