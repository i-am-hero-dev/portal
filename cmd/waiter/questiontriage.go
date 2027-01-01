// Package main — questiontriage.go registers the sorting of agents' questions
// to the owner. It is off unless QUESTION_TRIAGE_ENABLED is set and an
// Anthropic key is configured; the sweep that frees stuck questions always runs.
package main

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/llm"
	anthropicclient "iamhero.dev/internal/llm/anthropic"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/questiontriage"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/mg"
)

// projectQuestionRules reads the rules file of the project's repo.
type projectQuestionRules struct {
	repos tasktier.ProjectRepos
	files githubapp.QuestionRules
}

func (p projectQuestionRules) ProjectRules(ctx context.Context, tenantID string, projectID bson.ObjectID) (string, error) {
	repo, err := p.repos.ProjectRepo(ctx, projectID)
	if err != nil || repo == "" {
		return "", err
	}
	return p.files.Read(ctx, tenantID, repo)
}

// questionRules is nil without the GitHub App: the general rules apply alone.
func questionRules(cfg *config.Config, ses *mg.Session, rdb *redis.Client, log *zap.Logger) (questiontriage.Rules, error) {
	if cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" {
		return nil, nil
	}
	installs, err := newInstallations(ses, nil, log)
	if err != nil {
		return nil, fmt.Errorf("question triage installations: %w", err)
	}
	app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		return nil, fmt.Errorf("question triage github app client: %w", err)
	}
	keys, err := cfg.Encrypt.Keyring()
	if err != nil {
		log.Warn("GitHub token cache unavailable", zap.Error(err))
	}
	return projectQuestionRules{repos: tierwire.ProjectRepos(ses), files: githubapp.QuestionRules{App: app.WithTokenCache(rdb, keys, log)}}, nil
}

// buildQuestionTriageLLM is the triage's own client. Anthropic only: the daily
// limit is counted in Claude's prices, so an answer of another provider would
// not be counted. One request per call: each reservation covers exactly one,
// and Temporal's retry reserves again.
func buildQuestionTriageLLM(cfg config.LLMConfig, log *zap.Logger) llm.Client {
	return llm.NewLogged(anthropicclient.NewSingleTry(cfg.AnthropicKey, log), "anthropic", log)
}

// wireQuestionTriage registers the triage and its sweep. It returns the LLM
// client's close func.
func wireQuestionTriage(w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, rdb *redis.Client, taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) (func(), error) {
	events := eventstore.NewMongoStorage(ses)
	inbox, err := msgsvc.New(msgsvc.Config{Storage: msgstore.New(ses), Tasks: taskStorage, Logger: log.Named("agentmsg"), Sessions: events, Intervals: events})
	if err != nil {
		return nil, fmt.Errorf("question triage agent inbox: %w", err)
	}
	tasks, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: taskStorage},
		Storage:  taskStorage, ProjectStorage: projStorage, Publisher: pub, Watcher: inbox,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("question triage task service: %w", err)
	}
	log = log.Named("questiontriage")
	questiontriage.RegisterSweep(w, &questiontriage.Sweeper{Tasks: tasks, Store: taskStorage, Log: log})
	ctx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()
	if err = questiontriage.EnsureSchedule(ctx, tc, cfg.Temporal.TaskQueue); err != nil {
		return nil, err
	}
	if !cfg.LLM.QuestionTriageOn() {
		log.Info("question triage off: it needs QUESTION_TRIAGE_ENABLED and an Anthropic key")
		return func() {}, nil
	}
	rules, err := questionRules(cfg, ses, rdb, log)
	if err != nil {
		return nil, err
	}
	llmClient := buildQuestionTriageLLM(cfg.LLM, log)
	questiontriage.Register(w, &questiontriage.Triager{
		Tasks: tasks, Rules: rules, Budget: questiontriage.NewMongoBudget(ses, questiontriage.DailyLimitMicros), LLM: llmClient, Log: log,
	})
	log.Info("question triage registered", zap.String("model", questiontriage.Model))
	return func() {
		if cerr := llmClient.Close(); cerr != nil {
			log.Debug("close question triage LLM client", zap.Error(cerr))
		}
	}, nil
}
