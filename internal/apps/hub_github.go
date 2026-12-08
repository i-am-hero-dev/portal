package apps

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	githubapp "iamhero.dev/internal/github"
)

// registerGitHubCallback mounts the App install callback behind the session
// (HERO-116): the installation is bound to the signed-in person's tenant
// after GitHub confirms that person can access it.
func registerGitHubCallback(r fiber.Router, d *routeDeps, log *zap.Logger) {
	var authorize func(string) string
	if d.githubOAuth != nil {
		authorize = d.githubOAuth.AuthorizeURL
	}
	githubapp.NewCallback(d.installSvc, authorize, log).Register(r)
}
