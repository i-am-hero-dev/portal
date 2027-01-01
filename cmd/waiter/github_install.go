package main

import (
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/ghinstall"
	githubapp "iamhero.dev/internal/github"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tierrefresh"
	"iamhero.dev/pkg/mg"
)

func wireGitHubInstall(w worker.Worker, c client.Client, cfg *config.Config, mongo *mg.Session, rdb *redis.Client, projects tierwire.AllProjects, log *zap.Logger) error {
	if cfg.GitHubApp.ClientID == "" || cfg.GitHubApp.ClientSecret == "" {
		return nil
	}
	oauth, err := githubapp.NewOAuthClient(cfg.GitHubApp.ClientID, cfg.GitHubApp.ClientSecret)
	if err != nil {
		return err
	}
	keys, err := cfg.Encrypt.Keyring()
	if err != nil {
		log.Warn("GitHub installation verification disabled: no keyring", zap.Error(err))
		return nil
	}
	binder, err := newInstallations(mongo, oauth, log.Named("ghinstall"))
	if err != nil {
		return err
	}
	if cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != "" { // else no refresh runs
		refresh := &tierrefresh.Activity{
			Uses: tierwire.NewRepoUses(mongo, projects), Start: tierrefresh.NewStarter(c, cfg.Temporal.TaskQueue).Start, Log: log.Named("tierrefresh"),
		}
		binder.OnBound(refresh.StartTenant)
	}
	ghinstall.RegisterVerification(w, ghinstall.NewJobs(rdb, keys, c, cfg.Temporal.TaskQueue, log), binder)
	return nil
}
