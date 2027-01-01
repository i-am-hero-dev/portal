package apps

import (
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/ghinstall"
	githubapp "iamhero.dev/internal/github"
	runnersvc "iamhero.dev/internal/runner/service"
)

// registerGitHubCallback mounts the App install callback behind the session
// (HERO-116): the installation is bound to the signed-in person's tenant
// after GitHub confirms that person can access it.
func registerGitHubCallback(r fiber.Router, d *routeDeps, log *zap.Logger) {
	var authorize func(string) string
	if d.githubOAuth != nil {
		authorize = d.githubOAuth.AuthorizeURL
	}
	var jobs githubapp.VerificationJobs
	if d.installJobs != nil {
		jobs = d.installJobs
	}
	githubapp.NewCallback(jobs, authorize, log).Register(r)
}

func wireInstallJobs(cfg *config.Config, rdb *redis.Client, tc client.Client, oauth *githubapp.OAuthClient, log *zap.Logger) *ghinstall.Jobs {
	if oauth == nil || tc == nil {
		return nil
	}
	keys := keyring(cfg, log)
	if keys == nil {
		return nil
	}
	return ghinstall.NewJobs(rdb, keys, tc, cfg.Temporal.TaskQueue, log)
}

// wireRunnerApp makes the App client for branch delivery; nil (delivery by
// the runner's gh only) when the App key is not configured or unusable.
func wireRunnerApp(cfg *config.Config, rdb *redis.Client, installs githubapp.Installations, log *zap.Logger) runnersvc.AppGitHub {
	if cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" || installs == nil {
		log.Info("github app key not configured: runs deliver only through the runner's gh")
		return nil
	}
	c, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		log.Error("github app client for run delivery", zap.Error(err))
		return nil
	}
	return githubapp.RunnerDelivery{AppClient: c.WithTokenCache(rdb, keyring(cfg, log), log)}
}
