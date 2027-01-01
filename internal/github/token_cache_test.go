package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/utc"
)

func TestAppTokens_ReuseEncryptedCacheAcrossClients(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	keyring, err := crypto.NewKeyring("test", []byte("0123456789abcdef0123456789abcdef"), nil)
	require.NoError(t, err)
	key, _ := testKey(t)
	now := utc.Now()
	mints := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/repo/installation":
			_, _ = w.Write([]byte(`{"id":42}`))
		case "/app/installations/42/access_tokens":
			mints.Add(1)
			_, _ = fmt.Fprintf(w, `{"token":"fixture-token","expires_at":%q}`, now.Add(time.Hour).Format(time.RFC3339))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	apps := make([]*AppClient, 2)
	for i := range apps {
		a, clientErr := NewAppClient("123", key, bound(t, bindings{42: {"owner"}}))
		require.NoError(t, clientErr)
		apps[i] = a.WithTokenCache(rdb, keyring, zap.NewNop())
		apps[i].APIURL = srv.URL
	}
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			_, _, mintErr := apps[i%len(apps)].RepoToken(ctx, &ghinstall.Use{TenantID: "owner"}, "acme", "repo")
			errs <- mintErr
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, mints.Load())
	require.Len(t, mr.Keys(), 1)
	record, err := mr.Get(mr.Keys()[0])
	require.NoError(t, err)
	require.NotContains(t, record, "fixture-token")

	_, _, err = apps[0].RepoToken(ctx, &ghinstall.Use{TenantID: "other"}, "acme", "repo")
	require.ErrorIs(t, err, ErrAppNoAccess)
	token, _, err := apps[1].CachedToken(ctx, &ghinstall.Use{TenantID: "owner"}, "acme", "repo", true)
	require.NoError(t, err)
	require.Equal(t, "fixture-token", token)
	_, _, err = apps[1].CachedToken(ctx, &ghinstall.Use{TenantID: "other"}, "acme", "repo", true)
	require.ErrorIs(t, err, ErrAppNoAccess)
	_, _, err = apps[1].CachedToken(ctx, &ghinstall.Use{TenantID: "owner"}, "acme", "repo", false)
	require.Error(t, err)
	require.EqualValues(t, 1, mints.Load(), "cache-only lookup does not mint on a miss")
	_, _, err = apps[0].ReadToken(ctx, &ghinstall.Use{TenantID: "owner"}, "acme", "repo")
	require.NoError(t, err)
	require.EqualValues(t, 2, mints.Load(), "read and write permissions use different entries")

	mr.FastForward(51 * time.Minute)
	_, _, err = apps[1].RepoToken(ctx, &ghinstall.Use{TenantID: "owner"}, "acme", "repo")
	require.NoError(t, err)
	require.EqualValues(t, 3, mints.Load())
}
