// Package apps — hub_projects.go wires the project services: the project
// service itself and the PRD service behind the project Goals page.
package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assistant"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/project"
	projectsvc "iamhero.dev/internal/project/service"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/mg"
)

// wireProjects builds the project service and the PRD service. The PRD
// versions live in their own collection, so its index is ensured here.
func wireProjects(ctx context.Context, ses *mg.Session, projStorage project.Storage, taskStorage task.Storage,
	publisher event.Publisher, billing project.BillingChecker, log *zap.Logger,
) (*projectsvc.ProjectService, *projectsvc.PRDService, error) {
	projSvc, err := projectsvc.New(projectsvc.Config{
		Storage:        projStorage,
		TaskStorage:    taskStorage,
		Logger:         log,
		Publisher:      publisher,
		BillingChecker: billing,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("init project service: %w", err)
	}
	prdStorage := projectstore.NewPRDMongoStorage(ses)
	if err = prdStorage.EnsureIndexes(ctx); err != nil {
		return nil, nil, fmt.Errorf("ensure prd indexes: %w", err)
	}
	prdSvc, err := projectsvc.NewPRD(projectsvc.PRDConfig{Projects: projStorage, PRD: prdStorage, Logger: log.Named("prd")})
	if err != nil {
		return nil, nil, fmt.Errorf("init prd service: %w", err)
	}
	return projSvc, prdSvc, nil
}

// wireGoalsChat turns on the project goals chat: the assistant runs the PRD
// interview skill read from the private repo i-am-hero-dev/skill-prd with a
// read token of the iamhero GitHub App. Without the App key the chat is
// served but off, so the Goals page shows "not configured" instead of a 404.
func wireGoalsChat(cfg *config.Config, asst *assistant.Service, projects assistant.ProjectGetter, installs githubapp.Installations, log *zap.Logger) {
	if asst == nil {
		return
	}
	if cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" || installs == nil {
		log.Info("goals chat off: the github app key is not configured")
		asst.WithGoals(projects, nil)
		return
	}
	app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		log.Error("goals chat off: github app client", zap.Error(err))
		asst.WithGoals(projects, nil)
		return
	}
	asst.WithGoals(projects, assistant.NewGitHubSkill(app, "i-am-hero-dev", "skill-prd", "SKILL.md", "template.md"))
}
