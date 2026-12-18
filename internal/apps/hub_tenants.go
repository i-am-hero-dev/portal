package apps

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	tenanthandlers "iamhero.dev/internal/tenants/handlers"
	tenantservice "iamhero.dev/internal/tenants/service"
)

// registerTenants mounts the tenant switcher routes. They sit after the auth
// middlewares like every signed-in route: the handler reads the session.
func registerTenants(app *fiber.App, svc *tenantservice.Service, log *zap.Logger) {
	tenanthandlers.New(svc, log.Named("tenants")).RegisterRoutes(app)
}
