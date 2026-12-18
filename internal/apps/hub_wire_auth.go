// Package apps — hub_wire_auth.go wires authentication: providers, user
// storage, the email sender and the auth handlers (moved out of NewHub).
package apps

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/auth/service"
	"iamhero.dev/internal/auth/storage"
	"iamhero.dev/internal/event"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
)

// authWiring is what NewHub needs from the auth setup.
type authWiring struct {
	svc auth.AuthService
	// setSignupHook installs who is told about new users (the owner's notice).
	setSignupHook func(auth.SignupHook)
	view          *authapi.ViewHandler
	api           *authapi.Handler
	users         *storage.MongoStorage
	// tenants is the tenant registry: who may work in which tenant.
	tenants *tenantservice.Service
	audit   *auditstorage.MongoStorage
	// smtp is nil when SMTP is not configured; the event router uses it.
	smtp *provider.SMTPSender
}

func wireAuth(cfg *config.Config, rdb *redis.Client, ses *mg.Session, wmPublisher *event.WatermillPublisher, log *zap.Logger) (*authWiring, error) {
	registry, err := provider.NewRegistry(cfg, rdb)
	if err != nil {
		return nil, fmt.Errorf("init provider registry: %w", err)
	}
	users := storage.NewMongoStorage(ses, log)

	// Email sender: prefer async (Watermill) when available, fall back to sync SMTP.
	smtpSender := provider.NewSMTPSender(cfg.SMTP)
	var emailSender auth.EmailSender
	if smtpSender != nil && wmPublisher != nil {
		emailSender = auth.NewAsyncEmailSender(wmPublisher, log)
		log.Info("email delivery: async via Watermill")
	} else if smtpSender != nil {
		emailSender = smtpSender
		log.Info("email delivery: synchronous SMTP (Watermill unavailable)")
	}

	audit := auditstorage.NewMongoStorage(ses, log)
	svc := service.New(users, registry, rdb, keyring(cfg, log), emailSender, audit, log)
	tenantStore := tenantstorage.New(ses)
	ictx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = tenantStore.EnsureIndexes(ictx); err != nil {
		return nil, fmt.Errorf("tenant indexes: %w", err)
	}
	tenantSvc, err := tenantservice.New(tenantStore)
	if err != nil {
		return nil, fmt.Errorf("init tenants: %w", err)
	}
	svc.SetTenants(tenantSvc) // every new user gets their personal tenant
	// A magic link is a credential: it may be logged (no SMTP) only in dev/test.
	svc.SetLogMagicLinks(cfg.App.IsDevOrTest())
	logProviderAvailability(log, cfg, registry)

	// Handlers are created here and registered after the session middleware.
	enabled := authapi.BuildEnabledProviders(registry, cfg.SMTP.MagicLinkEnabled)
	return &authWiring{
		svc: svc, view: authapi.NewViewHandler(svc, enabled), api: authapi.New(svc, registry, log, cfg.SMTP.MagicLinkEnabled),
		users: users, tenants: tenantSvc, audit: audit, smtp: smtpSender, setSignupHook: svc.SetSignupHook,
	}, nil
}
