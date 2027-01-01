// Package main — contextreview.go registers the LLM merge review of new
// contexts (HERO-319 step 4).
package main

import (
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/event"
	"iamhero.dev/pkg/mg"
)

// wireContextReview registers the background check of new and redescribed
// contexts: by meaning (embeddings) and the LLM merge review. Without an
// LLM key only the meaning check runs. It returns the client's close func.
func wireContextReview(w worker.Worker, cfg *config.Config, ses *mg.Session, pub event.Publisher, log *zap.Logger) func() {
	llmClient := buildWaiterLLMClient(cfg.LLM, log)
	r := &contextreview.Reviewer{
		Contexts: ses.Collection(contexts.Collection), Thoughts: ses.Collection("thoughts"),
		Publisher: pub, Log: log.Named("contextreview"),
	}
	if llmClient != nil { // a typed nil would look like a client
		r.LLM = llmClient
	}
	contextreview.Register(w, r)
	log.Info("context review registered", zap.Bool("llm", llmClient != nil))
	return func() {
		if llmClient == nil {
			return
		}
		if err := llmClient.Close(); err != nil {
			log.Debug("close context review LLM client", zap.Error(err))
		}
	}
}
