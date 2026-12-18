package apps

import (
	"net/url"

	"github.com/gofiber/fiber/v3"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/signupnotice"
)

// firstVisit is the first-visit cookie middleware (where a visitor came
// from). It must run before every page route, the landing page included,
// so hub.go registers it with the other global middlewares.
func firstVisit(cfg *config.Config) fiber.Handler {
	host, secure := "", false
	if u, err := url.Parse(cfg.App.BaseURL); err == nil {
		host, secure = u.Hostname(), u.Scheme == "https"
	}
	return authapi.FirstVisit(host, secure)
}

// wireSignupNotice has the auth service start the owner's "new user" notice
// for every account it creates. The notice runs in the waiter; without
// Temporal the sign-up details are still stored on the user, only the notice
// is off.
func wireSignupNotice(cfg *config.Config, setHook func(auth.SignupHook), tc client.Client, log *zap.Logger) {
	if tc == nil {
		log.Info("new user notice off: no Temporal client")
		return
	}
	setHook(signupnotice.NewStarter(tc, cfg.Temporal.TaskQueue).Hook())
}
