package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/project"
	projectsvc "iamhero.dev/internal/project/service"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task"
	taskview "iamhero.dev/internal/task/handlers/view"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
)

// wireRepoFiles builds what shows the copies of linked repo files. The waiter
// makes the copies as the GitHub App; where it cannot, a file link is only a
// link and repo stays nil.
func (d *fileDeps) wireRepoFiles(ctx context.Context, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) error {
	d.stored = repofile.NewStore(ses)
	if err := d.stored.EnsureIndexes(ctx); err != nil {
		return err
	}
	if !mergesPRs(tc, cfg) {
		logctx.L(ctx, log).Info("copies of linked repo files off: needs Temporal and the GitHub App key")
		return nil
	}
	d.repo = repofile.NewService(d.stored, taskstore.NewMongoStorage(ses, log), keyring(cfg, log), cfg.App.BaseURL)
	return nil
}

// readLinkedFiles has the waiter read the files when the links of a task change,
// and drop them when the task or its project is deleted.
func (d *fileDeps) readLinkedFiles(tasks *tasksvc.TaskService, stored repofile.Tasks, projects *projectsvc.ProjectService, tc client.Client, cfg *config.Config) {
	if d.repo != nil {
		start := &repofile.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue, Store: d.stored, Tasks: stored}
		tasks.SetLinkFilesHook(start)
		projects.AddDeleteHook(start)
	}
}

// registerFileLinks mounts the routes where the address is the credential.
func registerFileLinks(app fiber.Router, d *routeDeps) {
	attachment.NewHandler(d.attachSvc, nil, nil).RegisterPublicRoutes(app)
	if d.repoFiles != nil {
		repofile.NewHandler(d.repoFiles, nil).RegisterPublicRoutes(app)
	}
}

// fileOwners find the task and the project of a file through their services, so the tenant
// and the areas of a token hold for attachments too.
func fileOwners(tasks task.Service, projects project.Service) (attachment.TaskChecker, attachment.ProjectChecker) {
	return func(ctx context.Context, taskID string) (bson.ObjectID, error) {
			t, err := tasks.GetByID(ctx, taskID)
			if err != nil {
				return bson.ObjectID{}, err
			}
			return t.ProjectID, nil
		}, func(ctx context.Context, projectID string) error {
			_, err := projects.GetByID(ctx, projectID)
			return err
		}
}

// registerFiles mounts the files of tasks and projects.
func registerFiles(protected fiber.Router, d *routeDeps, taskExists attachment.TaskChecker, projectExists attachment.ProjectChecker) {
	attachment.NewHandler(d.attachSvc, taskExists, projectExists).RegisterRoutes(protected)
	if d.repoFiles == nil {
		return
	}
	repofile.NewHandler(d.repoFiles, d.taskSvc.GetByID).RegisterRoutes(protected)
}

// registerTaskLinks mounts the Links panel. Without the GitHub App a linked repo
// file is only a link there.
func registerTaskLinks(protected fiber.Router, d *routeDeps, log *zap.Logger) {
	links := taskview.NewLinkHandler(d.taskSvc, log).WithLinkQueries(d.linkQueries)
	if d.repoFiles != nil { // a nil *Service in the interface would not be nil
		links.WithFiles(d.repoFiles)
	}
	links.RegisterRoutes(protected)
}
