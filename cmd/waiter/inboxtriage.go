// Package main — inboxtriage.go registers the inbox triage (HERO-315).
package main

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/inboxtriage"
	"iamhero.dev/pkg/mg"
)

// wireInboxTriage registers the every-minute triage sweep and its schedule.
// Without an LLM key it is off: the inbox then works as before, with no
// suggestions. It returns the client's close func.
func wireInboxTriage(w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, log *zap.Logger) (func(), error) {
	llmClient := buildWaiterLLMClient(cfg.LLM, log)
	if llmClient == nil {
		log.Info("inbox triage off: no LLM key")
		return func() {}, nil
	}
	store := inboxtriage.NewStore(ses.Collection("thoughts"), ses.Collection("projects"), ses.Collection("tasks"), ses.Collection(contexts.Collection))
	inboxtriage.Register(w, &inboxtriage.Triager{Store: store, LLM: llmClient})
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := inboxtriage.EnsureSchedule(sctx, c, cfg.Temporal.TaskQueue); err != nil {
		_ = llmClient.Close()
		return nil, err
	}
	log.Info("inbox triage registered", zap.String("model", inboxtriage.Model))
	return func() {
		if err := llmClient.Close(); err != nil {
			log.Debug("close triage LLM client", zap.Error(err))
		}
	}, nil
}
