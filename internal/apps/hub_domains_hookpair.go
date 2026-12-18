package apps

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/hookpair"
	hookpairhandlers "iamhero.dev/internal/hookpair/handlers"
	hookpairsvc "iamhero.dev/internal/hookpair/service"
	runnerstore "iamhero.dev/internal/runner/storage"
)

// hookpairTokens is what the hook login wiring needs from apitoken.Service:
// minting the token and revoking a computer's token.
type hookpairTokens interface {
	hookpair.Minter
	hookpairhandlers.ComputerTokens
}

// wireHookPair creates the `iamhero login` handler and registers its public
// routes (start, poll) on app. It must run before the session and API token
// middlewares: the machine has no credentials yet. The approval page is
// registered later, on the protected group.
func wireHookPair(app *fiber.App, cfg *config.Config, rdb *redis.Client, tokens hookpairTokens, runners hookpair.RunnerMinter, log *zap.Logger) (*hookpairhandlers.Handler, error) {
	svc, err := hookpairsvc.New(hookpairsvc.Config{
		Pairings: runnerstore.NewNamedPairingStore(rdb, "hookpair"),
		Limiter:  devicelogin.NewLimiter(rdb), Tokens: tokens, Log: log.Named("hookpair"),
	})
	if err != nil {
		return nil, fmt.Errorf("init hook login service: %w", err)
	}
	// One `iamhero login` may set up the runner as well (same approval).
	svc.SetRunners(runners)
	h := hookpairhandlers.New(svc, tokens, cfg.App.BaseURL)
	h.RegisterPublicRoutes(app)
	return h, nil
}
