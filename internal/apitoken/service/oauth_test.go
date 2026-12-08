package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var oauthIn = &apitoken.CreateInput{Name: "MCP · Claude", Scopes: []string{"tasks:write"}, ActorType: "agent"}

// An OAuth token expires; the refresh token renews it on the same record,
// once, for the same client only, and the old access value dies.
func TestOAuth_RefreshRotatesOnceAndExpires(t *testing.T) {
	svc, store := newSvc(t)
	now := utc.Now()
	svc.SetTimeFn(func() time.Time { return now })
	ctx := tenant.Set(context.Background(), "u1")

	g, err := svc.CreateOAuth(ctx, oauthIn, "client-a")
	require.NoError(t, err)
	assert.Equal(t, now.Add(apitoken.AccessTTL), g.AccessExpires)
	tok, err := svc.Authenticate(context.Background(), g.Access)
	require.NoError(t, err)

	_, err = svc.Refresh(context.Background(), g.Refresh, "client-b")
	require.ErrorIs(t, err, apitoken.ErrInvalidRefresh, "bound to its client")
	_, err = svc.Authenticate(context.Background(), g.Refresh)
	require.ErrorIs(t, err, apitoken.ErrInvalidToken, "a refresh token is not a bearer token")

	now = now.Add(apitoken.AccessTTL) // access value is over
	_, err = svc.Authenticate(context.Background(), g.Access)
	require.ErrorIs(t, err, apitoken.ErrInvalidToken)

	g2, err := svc.Refresh(context.Background(), g.Refresh, "client-a")
	require.NoError(t, err)
	got, err := svc.Authenticate(context.Background(), g2.Access)
	require.NoError(t, err)
	assert.Equal(t, tok.ID, got.ID, "same record: name, areas and history stay")
	assert.Len(t, store.Tokens, 1)

	_, err = svc.Refresh(context.Background(), g.Refresh, "client-a")
	require.ErrorIs(t, err, apitoken.ErrInvalidRefresh, "a refresh token works once")
}

// Revoking on the tokens page ends the refresh token too.
func TestOAuth_RevokeKillsRefresh(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := tenant.Set(context.Background(), "u1")
	g, err := svc.CreateOAuth(ctx, oauthIn, "c")
	require.NoError(t, err)
	tok, err := svc.Authenticate(context.Background(), g.Access)
	require.NoError(t, err)
	require.NoError(t, svc.Revoke(ctx, tok.ID.Hex()))
	_, err = svc.Refresh(context.Background(), g.Refresh, "c")
	require.ErrorIs(t, err, apitoken.ErrInvalidRefresh)
}

// "Revoke unused" takes tokens idle for StaleAfter and keeps the rest; the
// last use records the client IP.
func TestRevokeStale_AndLastUsedIP(t *testing.T) {
	svc, store := newSvc(t)
	now := utc.Now()
	svc.SetTimeFn(func() time.Time { return now })
	ctx := tenant.Set(context.Background(), "u1")
	old, _, err := svc.Create(ctx, &apitoken.CreateInput{Name: "old", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	_, usedPlain, err := svc.Create(ctx, &apitoken.CreateInput{Name: "used", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)

	now = now.Add(apitoken.StaleAfter + time.Hour)
	used, err := svc.Authenticate(apitoken.WithClientIP(context.Background(), "203.0.113.7"), usedPlain)
	require.NoError(t, err)
	assert.Equal(t, "203.0.113.7", store.Tokens[used.ID].LastUsedIP)

	n, err := svc.RevokeStale(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.NotNil(t, store.Tokens[old.ID].RevokedAt)
	assert.Nil(t, store.Tokens[used.ID].RevokedAt)
}
