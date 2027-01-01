package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/demo"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/publiclimit"
)

// limitWiring is what the hub needs from the rate limit setup: the middleware
// for routes ahead of the auth middlewares, the one that runs after them, and
// the hook the per-user plan limiter calls when it refuses a request.
type limitWiring struct {
	early, late fiber.Handler
	onRefused   func(ctx context.Context, limiter, keyKind string)
}

// wirePublicLimits builds the IP / user limits of the public routes and the
// owner notification. The owner is mailed (FEEDBACK_ADMIN_EMAILS, the same
// people who get feedback) at most once an hour per limiter; without SMTP or
// admin addresses the refusals are only logged.
func wirePublicLimits(cfg *config.Config, rdb *redis.Client, smtp *provider.SMTPSender, log *zap.Logger) *limitWiring {
	l := entitlements.NewRedisRateLimiter(rdb)
	rules := publiclimit.DefaultRules(publiclimit.RunnerBudget{API: cfg.Limits.RunnerAPIToken, Beat: cfg.Limits.RunnerBeatToken})
	opts := []publiclimit.Option{publiclimit.WithVisitorKey(demo.VisitorKey)}
	w := &limitWiring{}
	if admins := cfg.Feedback.AdminEmails(); smtp != nil && len(admins) > 0 {
		n := publiclimit.NewMailNotifier(publiclimit.NewRedisOnce(rdb),
			func(ctx context.Context, to, subject, body string) error { return smtp.Send(ctx, to, subject, body) },
			admins, log.Named("limitnotice"))
		opts = append(opts, publiclimit.WithNotifier(n))
		w.onRefused = n.Refused
	} else {
		log.Info("rate limit notices: not mailed (SMTP or FEEDBACK_ADMIN_EMAILS missing), logged only")
	}
	w.early = publiclimit.NewEarly(l, log.Named("publiclimit"), rules, opts...)
	w.late = publiclimit.NewLate(l, log.Named("publiclimit"), rules, opts...)
	return w
}
