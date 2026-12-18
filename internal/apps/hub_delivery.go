package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/service"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/ghinstall"
	ghinstallstorage "iamhero.dev/internal/ghinstall/storage"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/pkg/mg"
)

// wireDelivery builds the delivery records of tasks (HERO-99), fed by the
// GitHub App webhook. routes is the agentevent storage: its git_remote
// rules say which projects a repo belongs to; installs (HERO-116) says
// which tenants own the installation that sent an event.
func wireDelivery(ctx context.Context, ses *mg.Session, routes service.RepoRoutes, tasks service.Tasks, inbox service.Inbox, ci delivery.CIRecorder, publisher event.Publisher,
	app config.GitHubAppConfig, log *zap.Logger,
) (deliveries *service.Service, installs *ghinstall.Service, oauth *githubapp.OAuthClient, err error) {
	installs, oauth, err = wireInstalls(ctx, ses, app, log)
	if err != nil {
		return nil, nil, nil, err
	}
	store := storage.New(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, nil, nil, err
	}
	deliveries, err = service.New(service.Config{Storage: store, Routes: routes, Tasks: tasks, Installs: installs, Inbox: inbox, CI: ci, CIApps: app.CI.List(), Publisher: publisher, Logger: log.Named("delivery")})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("init delivery: %w", err)
	}
	return deliveries, installs, oauth, nil
}

// wireInstalls builds the installation bindings. Without the App's client
// secret the callback cannot check who installed it and says so; events
// then reach nobody.
func wireInstalls(ctx context.Context, ses *mg.Session, app config.GitHubAppConfig, log *zap.Logger) (*ghinstall.Service, *githubapp.OAuthClient, error) {
	store := ghinstallstorage.New(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, nil, err
	}
	var api ghinstall.AppAPI
	oauth, err := githubapp.NewOAuthClient(app.ClientID, app.ClientSecret)
	if err != nil {
		log.Warn("github app: no client id or secret, installations cannot be bound")
		oauth = nil
	} else {
		api = oauth
	}
	svc, err := ghinstall.New(store, api, log.Named("ghinstall"))
	return svc, oauth, err
}
