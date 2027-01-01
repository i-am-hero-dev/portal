package apps

import (
	"fmt"

	"github.com/redis/go-redis/v9"

	"iamhero.dev/internal/access"
	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/devicelogin"
	hookpairhandlers "iamhero.dev/internal/hookpair/handlers"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
)

// wireAccess creates the Access page (/settings/access). The page owns no
// state: it reads the session and token lists and hands a typed code to the
// browser sign-in, hook login and runner pairing flows, which keep their own
// limits and their own pages. Its routes are registered on the protected group.
func wireAccess(rdb *redis.Client, sessions *sessionWiring, tokens apitoken.Service, hook *hookpairhandlers.Handler, runners *runnerhandlers.Handler) (*access.Handler, error) {
	h, err := access.New(access.Config{
		Sessions: sessions.svc, Tokens: tokens, Browsers: sessions.device,
		Computers: hook.Pairing(), Runners: runners.Machines(), Limiter: devicelogin.NewLimiter(rdb),
	})
	if err != nil {
		return nil, fmt.Errorf("init access page: %w", err)
	}
	return h, nil
}
