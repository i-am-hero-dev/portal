package apps

import (
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/publish"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// hookPublish lets a question ask to publish a library, which the waiter does on
// the owner's yes. Off without a library, Temporal or the GitHub App key.
func hookPublish(tasks *tasksvc.TaskService, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) {
	libs, err := cfg.GitHubApp.LibraryList()
	if err != nil {
		log.Error("publishing of libraries off", zap.Error(err))
		return
	}
	if len(libs) == 0 || tc == nil || cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" {
		return
	}
	tasks.SetPublisher(&publish.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue, Libraries: publish.Libraries(libs), Verdicts: taskstore.NewCommentMongoStorage(ses, log)})
	log.Info("publishing of libraries on", zap.Int("libraries", len(libs)))
}
