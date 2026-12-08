// Package main — contextreview.go registers the LLM merge review of new
// contexts (HERO-319 step 4).
package main

import (
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/contextreview"
	"iamhero.dev/pkg/mg"
)

// wireContextReview registers the review workflow. Without an LLM key it is
// off (the hub does not start it either). It returns the client's close func.
func wireContextReview(w worker.Worker, cfg *config.Config, ses *mg.Session, log *zap.Logger) func() {
	llmClient := buildWaiterLLMClient(cfg.LLM, log)
	if llmClient == nil {
		log.Info("context review off: no LLM key")
		return func() {}
	}
	contextreview.Register(w, &contextreview.Reviewer{
		Contexts: ses.Collection(contexts.Collection), Thoughts: ses.Collection("thoughts"),
		LLM: llmClient, Log: log.Named("contextreview"),
	})
	log.Info("context review registered", zap.String("model", contextreview.Model))
	return func() {
		if err := llmClient.Close(); err != nil {
			log.Debug("close context review LLM client", zap.Error(err))
		}
	}
}
