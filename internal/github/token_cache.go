package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/reponame"
)

const tokenRefreshLead = 10 * time.Minute
const tokenRefreshLease = 35 * time.Second
const tokenCachePurpose = "github-installation-token"

var releaseTokenRefresh = redis.NewScript(
	`if redis.call("GET", KEYS[1]) == ARGV[1] then return redis.call("DEL", KEYS[1]) end return 0`,
)

type installationToken struct {
	Installation int64     `json:"installation"`
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type installationTokenCache struct {
	redis redis.UniversalClient
	keys  *crypto.Keyring
	log   *zap.Logger
}

// WithTokenCache shares encrypted tokens between hub and waiter.
func (a *AppClient) WithTokenCache(c redis.UniversalClient, keys *crypto.Keyring, log *zap.Logger) *AppClient {
	if c != nil && keys != nil {
		a.tokenCache = &installationTokenCache{redis: c, keys: keys, log: log}
	}
	return a
}

func (a *AppClient) mint(ctx context.Context, use *ghinstall.Use, owner, name string, perms map[string]string) (string, time.Time, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) {
		return "", time.Time{}, errx.Validation("bad repo name")
	}
	if a.tokenCache == nil {
		tok, err := a.mintUncached(ctx, use, owner, name, perms)
		return tok.Token, tok.ExpiresAt, err
	}
	key := a.tokenKey(owner, name, perms)
	tok, err := a.cachedMint(ctx, key, use, owner, name, perms)
	return tok.Token, tok.ExpiresAt, err
}

func (a *AppClient) tokenKey(owner, name string, perms map[string]string) string {
	permissions := make([]string, 0, len(perms))
	for _, p := range slices.Sorted(maps.Keys(perms)) {
		permissions = append(permissions, p+"="+perms[p])
	}
	return "github:app-token:" + a.appID + ":" + strings.ToLower(owner+"/"+name) + ":" + strings.Join(permissions, ",")
}

// CachedToken returns a bound token from Redis without calling GitHub.
func (a *AppClient) CachedToken(ctx context.Context, use *ghinstall.Use, owner, name string, write bool) (string, time.Time, error) {
	if a.tokenCache != nil {
		key := a.tokenKey(owner, name, repoPermissions(write))
		token, ok, err := a.tokenCache.load(ctx, key, a.now())
		if ok {
			if err := a.checkInstallation(ctx, use, owner, name, token.Installation); err != nil {
				return "", time.Time{}, err
			}
			return token.Token, token.ExpiresAt, nil
		}
		missing := "key " + key
		if err != nil {
			missing += ": " + err.Error()
		}
		// Whoever gives up on it logs: the hub reads on every poll of the runner.
		return "", time.Time{}, ghinstall.ErrTokenNotCached.Wrap(errors.New(missing))
	}
	return "", time.Time{}, ghinstall.ErrTokenNotCached
}

func (a *AppClient) cachedMint(ctx context.Context, key string, use *ghinstall.Use, owner, name string, perms map[string]string) (installationToken, error) {
	cache := a.tokenCache
	lockKey := key + ":refresh"
	lease := uuid.NewString()
	said := false // a broken entry is logged once, not on every turn of the wait
	read := func() (installationToken, bool) {
		token, ok, err := cache.load(ctx, key, a.now())
		if err != nil && !said {
			said = true
			cache.failed(ctx, "cached GitHub token not read", key, err)
		}
		return token, ok
	}
	for {
		if token, ok := read(); ok {
			if err := a.checkInstallation(ctx, use, owner, name, token.Installation); err != nil {
				return installationToken{}, err
			}
			return token, nil
		}
		locked, err := cache.redis.SetNX(ctx, lockKey, lease, tokenRefreshLease).Result()
		if err != nil { // a full Redis refuses this first of all writes
			cache.failed(ctx, "GitHub token not cached: refresh lock not taken", key, err)
			return a.mintUncached(ctx, use, owner, name, perms)
		}
		if locked {
			defer cache.unlock(ctx, lockKey, lease)
			// Reload once under the lease in case its former holder just saved.
			if token, ok := read(); ok {
				if err := a.checkInstallation(ctx, use, owner, name, token.Installation); err != nil {
					return installationToken{}, err
				}
				return token, nil
			}
			token, err := a.mintUncached(ctx, use, owner, name, perms)
			if err == nil {
				cache.save(ctx, key, &token, a.now())
			}
			return token, err
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return installationToken{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *installationTokenCache) unlock(ctx context.Context, key, lease string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = releaseTokenRefresh.Run(ctx, c.redis, []string{key}, lease).Err()
}

// load is the entry of the key; the error says why one that may be there could not be used.
func (c *installationTokenCache) load(ctx context.Context, key string, now time.Time) (installationToken, bool, error) {
	var tok installationToken
	raw, err := c.redis.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			err = nil
		}
		return tok, false, err
	}
	clear, err := c.keys.Open(raw, tokenCachePurpose, key)
	if err == nil {
		err = json.Unmarshal([]byte(clear), &tok)
	}
	if err != nil {
		return installationToken{}, false, fmt.Errorf("open the entry: %w", err)
	}
	return tok, tok.Installation > 0 && tok.Token != "" && tok.ExpiresAt.After(now.Add(tokenRefreshLead)), nil
}

func (c *installationTokenCache) save(ctx context.Context, key string, token *installationToken, now time.Time) {
	ttl := token.ExpiresAt.Sub(now) - tokenRefreshLead
	if token.Token == "" || ttl <= 0 {
		return
	}
	raw, err := json.Marshal(token)
	if err == nil {
		var sealed string
		if sealed, err = c.keys.Seal(string(raw), tokenCachePurpose, key); err == nil {
			err = c.redis.Set(ctx, key, sealed, ttl).Err()
		}
	}
	if err != nil { // the caller still has its token; who reads the cache will not
		c.failed(ctx, "GitHub token not cached", key, err)
	}
}

// failed logs what the cache could not do. The key names the app, repo and rights, no secret.
func (c *installationTokenCache) failed(ctx context.Context, msg, key string, err error) {
	logctx.L(ctx, c.log).Error(msg, zap.String("key", key), zap.Error(err))
}

func repoPermissions(write bool) map[string]string {
	if write {
		return map[string]string{"contents": permWrite, "pull_requests": permWrite}
	}
	return map[string]string{"contents": "read"}
}
