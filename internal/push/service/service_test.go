package service_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/push/testutil"
	"iamhero.dev/pkg/tenant"
)

// b64 is n zero bytes as base64url, a key of the right length.
func b64(n int) string { return base64.RawURLEncoding.EncodeToString(make([]byte, n)) }

func newSvc(t *testing.T, enabled bool) (*service.Service, *testutil.MemStore, *testutil.FakeSender) {
	t.Helper()
	store, fake := &testutil.MemStore{}, &testutil.FakeSender{Status: map[string]int{}}
	if !enabled {
		return service.New(store, nil, "", zap.NewNop()), store, fake
	}
	return service.New(store, fake, "PUBKEY", zap.NewNop()), store, fake
}

func in(endpoint string) service.SubscribeInput {
	return service.SubscribeInput{Endpoint: endpoint, P256dh: b64(65), Auth: b64(16), UserAgent: "Mozilla/5.0 (Macintosh) Chrome/120"}
}

func TestService_Subscribe_ValidatesInput(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, store, _ := newSvc(t, true)
	bad := in("https://push.example/ok")
	cases := map[string]service.SubscribeInput{
		"http endpoint":      in("http://push.example/x"),
		"loopback endpoint":  in("https://127.0.0.1/x"),
		"private endpoint":   in("https://10.0.0.5/x"),
		"localhost":          in("https://localhost/x"),
		"credentials":        in("https://u:p@push.example/x"),
		"not a url":          in("javascript:alert(1)"),
		"endpoint too long":  in("https://push.example/" + strings.Repeat("a", 2100)),
		"empty":              {},
		"short p256dh":       {Endpoint: bad.Endpoint, P256dh: b64(10), Auth: b64(16)},
		"short auth":         {Endpoint: bad.Endpoint, P256dh: b64(65), Auth: b64(3)},
		"auth not base64url": {Endpoint: bad.Endpoint, P256dh: b64(65), Auth: "!!!"},
	}
	for name, c := range cases {
		_, err := svc.Subscribe(ctx, "u1", c)
		require.ErrorIs(t, err, push.ErrBadSubscription, name)
	}
	assert.Zero(t, store.Count())
}

func TestService_Subscribe_StoresAndRefreshes(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, store, _ := newSvc(t, true)
	a, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err)
	b, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err)
	assert.Equal(t, a.ID, b.ID, "same endpoint = same device")
	assert.Equal(t, 1, store.Count())
	assert.False(t, a.CreatedAt.IsZero())
}

// Another account's endpoint is a conflict, never a takeover (HERO-264).
func TestService_Subscribe_RefusesEndpointOfAnotherTenant(t *testing.T) {
	svc, store, _ := newSvc(t, true)
	_, err := svc.Subscribe(tenant.Set(context.Background(), "u1"), "u1", in("https://push.example/a"))
	require.NoError(t, err)
	_, err = svc.Subscribe(tenant.Set(context.Background(), "u2"), "u2", in("https://push.example/a"))
	require.ErrorIs(t, err, push.ErrEndpointTaken)
	assert.Equal(t, 1, store.Count())
}

func TestService_Subscribe_LimitsDevices(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, _, _ := newSvc(t, true)
	for i := range push.MaxDevices {
		_, err := svc.Subscribe(ctx, "u1", in("https://push.example/"+string(rune('a'+i))))
		require.NoError(t, err)
	}
	_, err := svc.Subscribe(ctx, "u1", in("https://push.example/new"))
	require.ErrorIs(t, err, push.ErrTooManyDevices)
	_, err = svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err, "an existing device may refresh at the limit")
}

func TestService_Disabled(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, _, _ := newSvc(t, false)
	assert.False(t, svc.Enabled())
	_, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.ErrorIs(t, err, push.ErrDisabled)
	_, err = svc.SendTest(ctx, "u1")
	require.ErrorIs(t, err, push.ErrDisabled)
	require.NoError(t, svc.AgentWaiting(ctx, "u1", "r1", "mac", "HERO-1", "t"), "off is not a failure")
}

func TestService_AgentWaiting_SendsPayloadToThePersonsDevices(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, _, fake := newSvc(t, true)
	_, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err)
	_, err = svc.Subscribe(tenant.Set(context.Background(), "u2"), "u2", in("https://push.example/other"))
	require.NoError(t, err)

	long := strings.Repeat("title ", 60)
	require.NoError(t, svc.AgentWaiting(ctx, "u1", "run1", "studio-mac", "HERO-235", long))

	require.Equal(t, 1, fake.Total(), "only their own device")
	var p service.Payload
	require.NoError(t, json.Unmarshal(fake.Sent["https://push.example/a"][0], &p))
	assert.Equal(t, "studio-mac is waiting", p.Title)
	assert.True(t, strings.HasPrefix(p.Body, "HERO-235 title"))
	assert.LessOrEqual(t, len([]rune(p.Body)), 120, "body is truncated")
	assert.Equal(t, "/t/HERO-235", p.URL)
	assert.Equal(t, "run-run1", p.Tag)
}

func TestService_AgentWaiting_BadKeyNeverBecomesAURL(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, _, fake := newSvc(t, true)
	_, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err)
	require.NoError(t, svc.AgentWaiting(ctx, "u1", "r", "", "//evil.example/x", "t"))
	var p service.Payload
	require.NoError(t, json.Unmarshal(fake.Sent["https://push.example/a"][0], &p))
	assert.Equal(t, "/", p.URL)
	assert.Equal(t, "An agent is waiting", p.Title)
}

func TestService_AgentWaiting_GoneSubscriptionIsDeleted(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, store, fake := newSvc(t, true)
	for _, e := range []string{"https://push.example/live", "https://push.example/gone", "https://push.example/missing", "https://push.example/err"} {
		_, err := svc.Subscribe(ctx, "u1", in(e))
		require.NoError(t, err)
	}
	fake.Status["https://push.example/gone"] = 410
	fake.Status["https://push.example/missing"] = 404
	fake.Status["https://push.example/err"] = 500

	require.NoError(t, svc.AgentWaiting(ctx, "u1", "r", "mac", "HERO-1", "t"))

	left, err := store.ListByUser(ctx, "u1")
	require.NoError(t, err)
	eps := make([]string, 0, len(left))
	for _, s := range left {
		eps = append(eps, s.Endpoint)
	}
	assert.ElementsMatch(t, []string{"https://push.example/live", "https://push.example/err"}, eps, "410 and 404 delete; a 500 keeps the device")
}

// In a shared tenant a waiting run is the news of the person whose machine it
// is on, on every device of theirs and on nobody else's.
func TestService_AgentWaiting_OnlyTheRunOwner(t *testing.T) {
	svc, _, fake := newSvc(t, true)
	team, own := tenant.Set(context.Background(), "team"), tenant.Set(context.Background(), "alice")
	for _, d := range []struct {
		ctx      context.Context
		who, url string
	}{{team, "alice", "https://push.example/a1"}, {own, "alice", "https://push.example/a2"}, {team, "bob", "https://push.example/b"}} {
		_, err := svc.Subscribe(d.ctx, d.who, in(d.url))
		require.NoError(t, err)
	}
	require.NoError(t, svc.AgentWaiting(context.Background(), "alice", "r", "mac", "DEMO-1", "t"))
	assert.Equal(t, 2, fake.Total())
	assert.Empty(t, fake.Sent["https://push.example/b"])
}

func TestService_SendTest(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, _, fake := newSvc(t, true)
	_, err := svc.SendTest(ctx, "u1")
	require.ErrorIs(t, err, push.ErrNoDevices)
	_, err = svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err)
	res, err := svc.SendTest(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, 1, res.Sent)
	assert.Equal(t, 1, fake.Total())
}

func TestService_Remove(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	svc, store, _ := newSvc(t, true)
	sub, err := svc.Subscribe(ctx, "u1", in("https://push.example/a"))
	require.NoError(t, err)
	require.ErrorIs(t, svc.Remove(ctx, "u2", sub.ID.Hex()), push.ErrNotFound, "another user's id")
	require.ErrorIs(t, svc.Remove(ctx, "u1", "not-an-id"), push.ErrNotFound)
	require.NoError(t, svc.Remove(ctx, "u1", sub.ID.Hex()))
	assert.Zero(t, store.Count())
	require.NoError(t, svc.Unsubscribe(ctx, "u1", "https://push.example/never"), "unsubscribing an unknown device is fine")
}
