package service

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// TestHandleOAuthCallback_UnverifiedEmail is the takeover case: a provider
// account that merely CLAIMS the address of an existing user must neither link
// to that user nor create an account holding the address. Nothing is written.
func TestHandleOAuthCallback_UnverifiedEmail(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "google",
		info: &auth.ProviderUserInfo{ExternalID: "evil-1", Email: "victim@example.com", EmailVerified: false},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "google", "evil-1").Return(nil, errx.NotFound("not found"))

	_, err := svc.HandleOAuthCallback(ctx, "google", "code", "state")
	require.ErrorIs(t, err, auth.ErrEmailNotVerified)
	store.AssertNotCalled(t, "FindByEmail", mock.Anything, mock.Anything)
	store.AssertNotCalled(t, "AddProvider", mock.Anything, mock.Anything, mock.Anything)
	store.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

// TestHandleOAuthCallback_EmailIsNormalised: "Shared@Example.COM " from a
// provider finds the account stored as shared@example.com, so case or spaces
// cannot be used to dodge (or fake) a match.
func TestHandleOAuthCallback_EmailIsNormalised(t *testing.T) {
	store := new(mockStorage)
	existing := &model.User{ID: bson.NewObjectID(), Email: "shared@example.com"}
	mp := &mockProvider{
		name: "google",
		info: &auth.ProviderUserInfo{ExternalID: "g-9", Email: " Shared@Example.COM ", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "google", "g-9").Return(nil, errx.NotFound("not found"))
	store.On("FindByEmail", ctx, "shared@example.com").Return(existing, nil)
	store.On("AddProvider", ctx, existing.IDHex(), mock.AnythingOfType("model.AuthProvider")).Return(nil)

	user, err := svc.HandleOAuthCallback(ctx, "google", "code", "state")
	require.NoError(t, err)
	assert.Equal(t, existing.IDHex(), user.IDHex())
	store.AssertExpectations(t)
}

// miniRedis is an in-memory Redis (GETDEL and INCR supported) per test.
func miniRedis(t *testing.T) *redis.Client {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

// magicService builds a service on miniredis with an observed logger.
func magicService(t *testing.T, sender auth.EmailSender, logLinks bool) (*Service, *observer.ObservedLogs) {
	t.Helper()
	rdb := miniRedis(t)
	reg := provider.NewMockRegistry("email", &mockProvider{name: "email"})
	reg.SetMagicLink(provider.NewMagicLink(rdb, "http://localhost:3000"))
	core, logs := observer.New(zap.DebugLevel)
	return &Service{
		storage: new(mockStorage), registry: reg, rdb: rdb, keys: testKeys(t),
		log: zap.New(core), timeFn: utc.DefaultTimeFn(), emailSender: sender, logMagicLinks: logLinks,
	}, logs
}

func allLogText(logs *observer.ObservedLogs) string {
	var out string
	all := logs.All()
	for i := range all {
		e := &all[i]
		out += e.Message + " "
		for k, v := range e.ContextMap() {
			out += k + "=" + toString(v) + " "
		}
	}
	return out
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// TestHandleMagicLinkRequest_LogHygiene: the link is logged only when allowed
// (dev/test, no SMTP) and an address never appears in clear in the logs.
func TestHandleMagicLinkRequest_LogHygiene(t *testing.T) {
	cases := []struct {
		name     string
		sender   bool
		logLinks bool
		wantLink bool
	}{
		{"dev without SMTP logs the link", false, true, true},
		{"prod without SMTP does not log the link", false, false, false},
		{"with SMTP never logs the link", true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sender auth.EmailSender
			if tc.sender {
				m := new(mockEmailSender)
				m.On("Send", mock.Anything, "hero@example.com", mock.Anything, mock.Anything).Return(nil)
				sender = m
			}
			svc, logs := magicService(t, sender, tc.logLinks)

			_, err := svc.HandleMagicLinkRequest(context.Background(), "  Hero@Example.com ")
			require.NoError(t, err)

			text := allLogText(logs)
			assert.NotContains(t, text, "hero@example.com", "address must be hashed in logs")
			assert.Equal(t, tc.wantLink, containsLink(text), text)
		})
	}
}

func containsLink(s string) bool {
	return len(s) > 0 && (indexOf(s, "/auth/magic-link/verify?token=") >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// TestHandleMagicLinkRequest_RateLimit: the fourth request of the same
// IP+address inside the window is refused and sends nothing.
func TestHandleMagicLinkRequest_RateLimit(t *testing.T) {
	sender := new(mockEmailSender)
	sender.On("Send", mock.Anything, "hero@example.com", mock.Anything, mock.Anything).Return(nil)
	svc, _ := magicService(t, sender, false)
	ctx := auth.WithClientIP(context.Background(), "203.0.113.7")

	for i := 0; i < 3; i++ {
		_, err := svc.HandleMagicLinkRequest(ctx, "hero@example.com")
		require.NoError(t, err, "request %d", i+1)
	}
	_, err := svc.HandleMagicLinkRequest(ctx, "Hero@example.com") // same mailbox, different spelling
	require.ErrorIs(t, err, auth.ErrRateLimited)
	sender.AssertNumberOfCalls(t, "Send", 3)

	// Another IP asking for the same address has its own pair budget...
	_, err = svc.HandleMagicLinkRequest(auth.WithClientIP(context.Background(), "198.51.100.1"), "hero@example.com")
	require.NoError(t, err)
	// ...but the per-address budget (5/hour, the refused call counts too)
	// still catches a flood spread over many IPs.
	_, err = svc.HandleMagicLinkRequest(auth.WithClientIP(context.Background(), "198.51.100.2"), "hero@example.com")
	require.ErrorIs(t, err, auth.ErrRateLimited)
}
