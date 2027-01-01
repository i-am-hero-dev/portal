package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	authstorage "iamhero.dev/internal/auth/storage"
	"iamhero.dev/internal/live"
	tenanthandlers "iamhero.dev/internal/tenants/handlers"
	"iamhero.dev/internal/tenants/leave"
	tenantservice "iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/logctx"
)

// registerTenants mounts the tenant switcher routes. They sit after the auth
// middlewares like every signed-in route: the handler reads the session.
func registerTenants(app *fiber.App, svc *tenantservice.Service, log *zap.Logger) {
	tenanthandlers.New(svc, log.Named("tenants")).RegisterRoutes(app)
}

// newTenantPeople builds Settings → Tenants and the invite link. A change of a
// tenant's people or links reaches the open pages of each member.
func newTenantPeople(svc *tenantservice.Service, users *authstorage.MongoStorage, hub *live.Hub, baseURL string, log *zap.Logger) *tenanthandlers.People {
	svc.OnPeopleChange(func(userID string) { hub.SettingsList(userID, live.ListTenants) })
	svc.OnLeave(func(_ context.Context, tenantID, userID string) { hub.EndStreams(tenantID, userID) })
	return tenanthandlers.NewPeople(svc, users.DisplayNames, baseURL, log.Named("tenants"))
}

// wireLeaving starts the cleanup in the waiter when a membership ends. When it
// cannot be started now, the waiter's sweep finds the row within minutes; the
// person has no access meanwhile either way.
func wireLeaving(svc *tenantservice.Service, tc client.Client, cfg *config.Config, log *zap.Logger) {
	if tc == nil {
		log.Warn("cleanup after a member leaves waits for the waiter: no Temporal client")
		return
	}
	start := leave.NewStarter(tc, cfg.Temporal.TaskQueue)
	svc.OnLeave(func(ctx context.Context, tenantID, userID string) {
		if err := start.Start(ctx, leave.Input{TenantID: tenantID, UserID: userID}); err != nil {
			logctx.L(ctx, log).Error("start the cleanup after a member left", zap.String("tenant", tenantID), zap.String("userID", userID), zap.Error(err))
		}
	})
}
