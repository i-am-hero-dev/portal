package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	adminhandlers "iamhero.dev/internal/admin/handlers"
	adminprobe "iamhero.dev/internal/admin/probe"
	adminservice "iamhero.dev/internal/admin/service"
	adminstorage "iamhero.dev/internal/admin/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/page"
)

// registerAdmin mounts the owner-only /admin page. The owners are the same
// FEEDBACK_ADMIN_EMAILS list as feedback. It is registered after registerRoutes
// on purpose: a visitor who is not signed in then gets what any unknown
// address gets (the sign-in answer), so /admin looks like every other path
// that does not exist, and a signed-in non-owner gets 404.
func registerAdmin(app *fiber.App, cfg *config.Config, store *adminstorage.Mongo, users auth.AuthService, pages *page.Service, ents *entitlements.Service, tc client.Client, log *zap.Logger) error {
	svc, err := adminservice.New(store)
	if err != nil {
		return fmt.Errorf("admin: %w", err)
	}
	svc.WithUsage(ents, log.Named("admin"))
	if tc != nil {
		svc.WithProbe(adminprobe.New(tc, cfg.Temporal.TaskQueue))
	}
	email := func(ctx context.Context, userID string) (string, error) {
		u, err := users.GetCurrentUser(ctx, userID)
		if err != nil {
			return "", err
		}
		return u.Email, nil
	}
	gate := adminhandlers.Gate(cfg.Feedback.AdminEmails(), email)
	h := adminhandlers.New(svc, gate, log.Named("admin"))
	if pages != nil {
		h.WithPages(pageModerator{svc: pages})
	}
	h.RegisterRoutes(app)
	return nil
}
