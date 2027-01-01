// Package main — taskreview.go registers the review of agent-made tasks
// against the project PRD. It is off unless TASK_REVIEW_ENABLED is set and an
// Anthropic key is configured (the hub does not lock tasks otherwise either).
package main

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/llm"
	anthropicclient "iamhero.dev/internal/llm/anthropic"
	projectstore "iamhero.dev/internal/project/storage"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/taskreview"
	"iamhero.dev/pkg/mg"
)

// buildTaskReviewLLM is the review's own model client: Anthropic only, with no
// fallback to another provider. The review prompt is tuned for Claude and a
// verdict from another model was never measured against the owner's decisions,
// so when Anthropic is down the review fails open (the task is let through and
// says why) instead of asking a model nobody checked. Tier prediction and the
// other jobs keep the shared client with its fallback. No Anthropic key means
// no review, even when an OpenAI key is set.
func buildTaskReviewLLM(cfg config.LLMConfig, log *zap.Logger) llm.Client {
	if cfg.AnthropicKey == "" {
		return nil
	}
	return llm.NewLogged(anthropicclient.New(cfg.AnthropicKey, log), "anthropic", log)
}

// wireTaskReview registers the review workflow and its activities. It returns
// the LLM client's close func.
func wireTaskReview(w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) (func(), error) {
	if !cfg.LLM.TaskReview {
		log.Info("task review off: TASK_REVIEW_ENABLED is not set")
		return func() {}, nil
	}
	llmClient := buildTaskReviewLLM(cfg.LLM, log)
	if llmClient == nil {
		log.Info("task review off: no Anthropic key")
		return func() {}, nil
	}
	// A task service and a comment service of their own: the verdict's status
	// move, rewrite and comment get the same history and events as any other.
	tasks, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: taskStorage},
		Storage:  taskStorage, ProjectStorage: projStorage, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return nil, err
	}
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: taskStorage, Publisher: pub, Logger: log,
	})
	if err != nil {
		return nil, err
	}
	budget := taskstore.NewReviewBudgetStorage(ses)
	ictx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = budget.EnsureIndexes(ictx); err != nil {
		return nil, err
	}
	reviewer := &taskreview.Reviewer{
		Tasks: tasks, Comments: comments, Projects: projStorage, Store: taskStorage, Budget: budget, LLM: llmClient, Log: log.Named("taskreview"),
	}
	taskreview.Register(w, reviewer)
	if err = wireTaskReviewJobs(w, c, cfg, ses, taskStorage, reviewer, pub, log); err != nil {
		return nil, err
	}
	log.Info("task review registered", zap.String("model", taskreview.Model))
	return func() {
		if cerr := llmClient.Close(); cerr != nil {
			log.Debug("close task review LLM client", zap.Error(cerr))
		}
	}, nil
}
