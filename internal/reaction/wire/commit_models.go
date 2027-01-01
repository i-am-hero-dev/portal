package wire

import (
	"go.uber.org/zap"

	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/reaction"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// CommitModels tells which models wrote a commit of a default branch.
func CommitModels(ses *mg.Session, commits reaction.Commits, log *zap.Logger) *reaction.CommitModels {
	records, runs := deliverystore.New(ses), runnerstore.NewRunStorage(ses)
	return &reaction.CommitModels{
		Epic: &reaction.EpicModels{
			Opinion: &reaction.SecondOpinion{Workers: Workers(ses, log), Commits: commits, Comments: taskstore.NewCommentMongoStorage(ses, log), Codex: runs},
			Records: reaction.NewStore(ses), Deliveries: records, Runs: runs,
		},
		Deliveries: records, Task: taskstore.NewMongoStorage(ses, log).FindByID,
	}
}
