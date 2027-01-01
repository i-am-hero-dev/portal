// Package apps — hub_wire_auth.go wires authentication: providers, user
// storage, the email sender and the auth handlers (moved out of NewHub).
package apps

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/auth/mailjob"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/internal/auth/service"
	"iamhero.dev/internal/auth/storage"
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

func wireAuth(cfg *config.Config, rdb *redis.Client, ses *mg.Session, tc client.Client, log *zap.Logger) (*authWiring, error) {
	registry, err := provider.NewRegistry(cfg, rdb)
	if err != nil {
		return nil, fmt.Errorf("init provider registry: %w", err)
	}
	users := storage.NewMongoStorage(ses, log)

	smtpSender := provider.NewSMTPSender(cfg.SMTP)
	var queue *mailjob.Sender
	if smtpSender != nil && cfg.SMTP.MagicLinkEnabled {
		queue = mailjob.NewSender(rdb, keyring(cfg, log), tc, cfg.Temporal.TaskQueue)
	}
	emailSender, deliveryReady := magicLinkDelivery(queue, cfg.App.IsDevOrTest())
	if !deliveryReady && cfg.SMTP.MagicLinkEnabled {
		log.Warn("magic link delivery unavailable: async SMTP delivery is not configured")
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
	wireLeaving(tenantSvc, tc, cfg, log)
	svc.SetTenants(tenantSvc) // every new user gets their personal tenant
	// A magic link is a credential: it may be logged (no SMTP) only in dev/test.
	svc.SetLogMagicLinks(cfg.App.IsDevOrTest())
	logProviderAvailability(log, cfg, registry)

	// Handlers are created here and registered after the session middleware.
	enabled := authapi.BuildEnabledProviders(registry, cfg.SMTP.MagicLinkEnabled && deliveryReady)
	api := authapi.New(svc, registry, log, cfg.SMTP.MagicLinkEnabled)
	api.SetMagicLinkDeliveryAvailable(deliveryReady)
	return &authWiring{
		svc: svc, view: authapi.NewViewHandler(svc, enabled), api: api,
		users: users, tenants: tenantSvc, audit: audit, smtp: smtpSender, setSignupHook: svc.SetSignupHook,
	}, nil
}

// magicLinkDelivery enables sign-in mail only if the waiter can be queued.
// Development still supports logging a link with no mail queue.
func magicLinkDelivery(queue *mailjob.Sender, dev bool) (auth.EmailSender, bool) {
	if queue != nil {
		return queue, true
	}
	return nil, dev
}
