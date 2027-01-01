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

// tokenRig is an App client with a token cache, a GitHub that numbers the
// tokens it mints, and a clock the test moves. Redis has a clock of its own,
// which stands still: the client alone must refuse a token that is too old.
type tokenRig struct {
	app   *AppClient
	bound bindings
	now   time.Time
	mints atomic.Int32
}

func newTokenRig(t *testing.T) *tokenRig {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	keyring, err := crypto.NewKeyring("test", []byte("0123456789abcdef0123456789abcdef"), nil)
	require.NoError(t, err)
	key, _ := testKey(t)
	rig := &tokenRig{bound: bindings{42: {"alice"}}, now: utc.Now().Truncate(time.Second)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/repo/installation" {
			_, _ = w.Write([]byte(`{"id":42}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"token":"token-%d","expires_at":%q}`, rig.mints.Add(1), rig.now.Add(time.Hour).Format(time.RFC3339))
	}))
	t.Cleanup(srv.Close)
	rig.app, err = NewAppClient("123", key, bound(t, rig.bound))
	require.NoError(t, err)
	rig.app.WithTokenCache(rdb, keyring, zap.NewNop())
	rig.app.APIURL = srv.URL
	rig.app.now = func() time.Time { return rig.now }
	return rig
}

func (r *tokenRig) push(tenantID string) (string, error) {
	token, _, err := r.app.RepoToken(context.Background(), &ghinstall.Use{TenantID: tenantID}, "acme", "repo")
	return token, err
}

func TestAppTokens_OneMintUntilTenMinutesAreLeft(t *testing.T) {
	r := newTokenRig(t)
	for range 20 { // the last one is asked 47.5 minutes after the first
		token, err := r.push("alice")
		require.NoError(t, err)
		require.Equal(t, "token-1", token)
		r.now = r.now.Add(150 * time.Second)
	}
	r.now = r.now.Add(time.Minute) // 51 minutes: 9 are left
	token, err := r.push("alice")
	require.NoError(t, err)
	require.Equal(t, "token-2", token)
	require.EqualValues(t, 2, r.mints.Load())
}

func TestAppTokens_CachedTokenNeedsTheBindingEveryTime(t *testing.T) {
	r := newTokenRig(t)
	_, err := r.push("alice")
	require.NoError(t, err)
	refused := func(tenantID string) {
		t.Helper()
		token, pushErr := r.push(tenantID)
		require.ErrorIs(t, pushErr, ErrAppNoAccess)
		require.Empty(t, token)
		token, _, pushErr = r.app.CachedToken(context.Background(), &ghinstall.Use{TenantID: tenantID}, "acme", "repo", true)
		require.ErrorIs(t, pushErr, ErrAppNoAccess)
		require.Empty(t, token)
	}
	refused("bob")
	r.bound[42] = nil
	refused("alice")
	r.bound[42] = []string{"alice"}
	token, err := r.push("alice")
	require.NoError(t, err)
	require.Equal(t, "token-1", token, "the token was cached all the time")
}

func TestAppTokens_ConcurrentCallsMintOnce(t *testing.T) {
	r := newTokenRig(t)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if token, err := r.push("alice"); err != nil || token != "token-1" {
				t.Errorf("got %q, %v", token, err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, r.mints.Load())
}
