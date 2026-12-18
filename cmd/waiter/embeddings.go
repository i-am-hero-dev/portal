// Package main — embeddings.go registers task embedding (HERO-104).
package main

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/embedding"
	embedtemporal "iamhero.dev/internal/embedding/temporal"
	"iamhero.dev/pkg/mg"
)

// wireEmbeddings registers the embedding workflow, its Store activity and
// the every-minute sweep (with its schedule) on the main worker, and starts a second worker on the CPU queue that embeds
// with the local Ollama (the fallback when no gpu-box worker picks a batch up).
// It returns a stop func for the CPU worker; nil when embeddings are off.
func wireEmbeddings(w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, log *zap.Logger) (func(), error) {
	store := embedding.NewStore(ses.Collection("taskEmbeddings"))
	embedtemporal.RegisterStore(w, store) // always: a started workflow must find its worker
	// Proactive fill: every minute the sweep embeds new and edited tasks.
	embedtemporal.RegisterSweep(w, embedding.NewSweeper(ses.Collection("tasks"), ses.Collection("taskEmbeddings"), cfg.Embed.Model))
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := embedtemporal.EnsureSweepSchedule(sctx, c, cfg.Temporal.TaskQueue); err != nil {
		return nil, err
	}
	if cfg.Embed.FallbackURL == "" {
		log.Info("embedding CPU worker off: no EMBED_FALLBACK_URL")
		return func() {}, nil
	}
	cpu, err := embedding.NewClient(cfg.Embed.Model, log.Named("embed-cpu"),
		embedding.Endpoint{Name: "cpu", URL: cfg.Embed.FallbackURL, Token: cfg.Embed.FallbackToken, Timeout: 4 * time.Minute})
	if err != nil {
		return nil, err
	}
	// One batch at a time: the CPU is shared with the other apps on the host.
	cw := worker.New(c, embedtemporal.QueueCPU, worker.Options{MaxConcurrentActivityExecutionSize: 1})
	embedtemporal.RegisterEmbed(cw, cpu)
	if err := cw.Start(); err != nil {
		return nil, err
	}
	log.Info("embedding CPU worker started", zap.String("queue", embedtemporal.QueueCPU), zap.String("model", cfg.Embed.Model))
	return cw.Stop, nil
}
