package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/utc"
)

// A full Redis refuses the save: the caller keeps its token, and the log says why it is gone.
func TestAppTokens_ARefusedSaveIsLogged(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	keyring, err := crypto.NewKeyring("test", []byte("0123456789abcdef0123456789abcdef"), nil)
	require.NoError(t, err)
	core, logs := observer.New(zap.ErrorLevel)
	cache := &installationTokenCache{redis: rdb, keys: keyring, log: zap.New(core)}
	mr.SetError("OOM command not allowed when used memory > 'maxmemory'.")
	cache.save(context.Background(), "the-key", &installationToken{Installation: 42, Token: "fixture-token",
		ExpiresAt: utc.Now().Add(tokenRefreshLead * 3)}, utc.Now())
	require.Equal(t, 1, logs.FilterMessage("GitHub token not cached").Len())
	require.Equal(t, "the-key", logs.All()[0].ContextMap()["key"])

	// A full Redis refuses the lock before any save: that is said too.
	key, _ := testKey(t)
	full, err := NewAppClient("123", key, bound(t, bindings{}))
	require.NoError(t, err)
	full.WithTokenCache(rdb, keyring, zap.New(core))
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	full.APIURL = srv.URL
	_, _, err = full.ReadToken(context.Background(), &ghinstall.Use{TenantID: "owner"}, "acme", "repo")
	require.ErrorIs(t, err, ErrAppNoAccess)
	require.Equal(t, 1, logs.FilterMessage("GitHub token not cached: refresh lock not taken").Len())
	mr.SetError("")
	app := &AppClient{appID: "123", now: utc.Now, tokenCache: cache}
	_, _, err = app.CachedToken(context.Background(), nil, "acme", "repo", false)
	require.ErrorIs(t, err, ghinstall.ErrTokenNotCached)
	require.ErrorContains(t, err, "key github:app-token:123:acme/repo:contents=read")
}
