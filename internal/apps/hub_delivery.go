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
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/mg"
)

// deliveryTenants is what deliveries ask the tenants registry.
type deliveryTenants interface {
	service.Tenants
	ghinstall.Members
}

// wireDelivery builds the delivery records of tasks (HERO-99), fed by the
// GitHub App webhook. routes is the agentevent storage: its git_remote
// rules say which projects a repo belongs to; installs (HERO-116) says
// which tenants own the installation that sent an event; tenants and projects
// say which of them get its new issues and PRs in the inbox.
func wireDelivery(ctx context.Context, ses *mg.Session, routes service.RepoRoutes, tasks service.Tasks, inbox service.Inbox, tenants deliveryTenants, projects service.Projects, ci delivery.CIRecorder, publisher event.Publisher,
	app *config.GitHubAppConfig, log *zap.Logger,
) (deliveries *service.Service, installs *ghinstall.Service, oauth *githubapp.OAuthClient, err error) {
	installs, oauth, err = wireInstalls(ctx, ses, app, tenants, log)
	if err != nil {
		return nil, nil, nil, err
	}
	store := storage.New(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, nil, nil, err
	}
	deliveries, err = service.New(service.Config{Storage: store, Routes: routes, Tasks: tasks, Installs: installs, Inbox: inbox, Tenants: tenants, Projects: projects, CI: ci, CIApps: app.CI.List(), Publisher: publisher, Logger: log.Named("delivery")})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("init delivery: %w", err)
	}
	return deliveries, installs, oauth, nil
}

// wireInstalls builds the installation bindings. Without the App's client
// secret the callback cannot check who installed it and says so; events
// then reach nobody.
func wireInstalls(ctx context.Context, ses *mg.Session, app *config.GitHubAppConfig, members ghinstall.Members, log *zap.Logger) (*ghinstall.Service, *githubapp.OAuthClient, error) {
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
	svc, err := ghinstall.New(store, api, runnerstore.NewDefaultStorage(ses), members, log.Named("ghinstall"))
	return svc, oauth, err
}
