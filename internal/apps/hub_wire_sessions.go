// Package apps — hub_wire_sessions.go wires session records (the Sessions
// list, revoke, area-limited sessions) and the device sign-in flow.
package apps

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/demo"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/usersession"
	sessionstore "iamhero.dev/internal/usersession/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/version"
)

// sessionWiring is what NewHub and registerRoutes need from the session setup.
type sessionWiring struct {
	svc *usersession.Service
	// guard ties each request to its session record (revoke, expiry, area limit).
	guard  fiber.Handler
	device *devicelogin.Handler
}

func wireSessions(ctx context.Context, cfg *config.Config, rdb *redis.Client, ses *mg.Session, aw *authWiring, projects project.Service, log *zap.Logger) (*sessionWiring, error) {
	store := sessionstore.NewMongoStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure user session indexes: %w", err)
	}
	svc := usersession.New(store, aw.audit, log.Named("usersession"))
	aw.api.SetSessions(svc)
	aw.view.SetSessionManager(svc)
	device, err := devicelogin.NewHandler(devicelogin.HandlerConfig{
		Service: devicelogin.New(devicelogin.NewStore(rdb), devicelogin.NewLimiter(rdb), aw.audit),
		Users:   aw.svc, Areas: projects, Sessions: svc, Log: log.Named("devicelogin"),
		BaseURL: cfg.App.BaseURL, SecureCookie: cfg.App.SecureCookies(),
	})
	if err != nil {
		return nil, fmt.Errorf("init device login: %w", err)
	}
	return &sessionWiring{svc: svc, guard: usersession.Guard(svc, projects, rdb, log), device: device}, nil
}

// flushLastSeenOnShutdown persists the in-flight Redis lastSeen keys to
// MongoDB when the server stops (at most 5 minutes of data would be lost).
func flushLastSeenOnShutdown(app *fiber.App, rdb *redis.Client, users auth.UserStorage, log *zap.Logger) {
	// After the last request and before Redis closes: the keys are read from Redis.
	onShutdown(app, log, phaseFlush, "flush lastSeen", func() error {
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer flushCancel()
		authmw.FlushLastSeenKeys(flushCtx, rdb, users, log)
		return nil
	})
}

// useAuthMiddlewares installs, in this order: the session, the tenant from
// the session, the session guard (revoke / expiry / area limit), the bearer
// API token middleware (scripts, agents: sets tenant+actor like a session)
// and the debounced last-seen stamp (5 min TTL, flushed on shutdown). Routes
// registered on app before this call (webhooks, runners) skip all of them.
func useAuthMiddlewares(app *fiber.App, cfg *config.Config, sessions *sessionWiring, apiTokens, rateLimit, publicLate fiber.Handler, rdb *redis.Client, users auth.UserStorage, members authmw.MemberChecker, log *zap.Logger) {
	app.Use(authmw.NewSessionMiddleware(cfg, rdb, tokenhandlers.TokenAllowedPath))
	app.Use(authmw.TenantInjection(members, log))
	app.Use(sessions.guard)
	app.Use(demo.Restrict()) // a demo session gets 403 on identity and outside-world routes (HERO-259)
	app.Use(apiTokens)
	app.Use(rateLimit) // per-user plan limits; needs tenant and actor from the middlewares above (HERO-260)
	app.Use(publicLate) // user-or-IP limits of the public routes; needs the tenant too
	app.Use(authmw.LastSeen(rdb, users, log))
	flushLastSeenOnShutdown(app, rdb, users, log)
}

// registerDemo mounts POST /demo, the public "Try the demo" button of the
// landing page (HERO-259). It must come after useAuthMiddlewares: starting a
// session needs the Redis session middleware.
func registerDemo(app *fiber.App, cfg *config.Config, sessions *sessionWiring, users auth.AuthService, tenants demo.Tenants, rdb *redis.Client, log *zap.Logger) {
	h := demo.NewHandler(sessions.svc, users, entitlements.NewRedisRateLimiter(rdb), log.Named("demo"))
	if cfg.App.QAAccounts {
		h.EnableQA(tenants, version.GitCommit)
	}
	h.RegisterRoutes(app)
}
