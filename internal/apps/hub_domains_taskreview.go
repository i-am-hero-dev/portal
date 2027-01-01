package apps

import (
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/taskreview"
	reviewhandlers "iamhero.dev/internal/taskreview/handlers"
	"iamhero.dev/pkg/mg"
)

// hookTaskReview turns the PRD review of agent-made tasks on: the task service
// marks and locks such a task when it is created, and a workflow in the waiter
// reviews it. Both need the switch and an Anthropic key, and the lock also needs Temporal: without
// a client nothing would ever review the task.
func hookTaskReview(tasks *tasksvc.TaskService, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) {
	if !cfg.LLM.TaskReview {
		log.Info("task review off: TASK_REVIEW_ENABLED is not set")
		return
	}
	if cfg.LLM.AnthropicKey == "" {
		// The waiter runs the review on Anthropic only (no fallback to another
		// provider): without that key nothing would review, so do not lock.
		log.Info("task review off: no Anthropic key")
		return
	}
	if tc == nil {
		log.Info("task review off: no Temporal client")
		return
	}
	tasks.SetReviewGate(true)
	store := taskstore.NewMongoStorage(ses, log)
	tasks.AddCreateHook(taskreview.NewStarter(tc, cfg.Temporal.TaskQueue, store, log.Named("taskreview")))
	log.Info("task review on", zap.String("model", taskreview.Model))
}

// newTaskReviewHandler serves the PRD review block of the task page. It is
// always on, also with the switch off: verdicts already given stay visible and
// can still be reversed.
func newTaskReviewHandler(tasks task.Service, comments task.CommentService, store *taskstore.MongoStorage, log *zap.Logger) *reviewhandlers.Handler {
	return reviewhandlers.New(tasks, &taskreview.Reverser{Tasks: tasks, Comments: comments, Store: store, Log: log})
}
