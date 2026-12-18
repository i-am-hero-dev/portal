// Package apps — hub_wire_embed.go wires semantic task search (HERO-104).
package apps

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/embedding"
	"iamhero.dev/pkg/mg"
)

// wireEmbeddings builds the embedding service: gpu-box first, the local CPU
// Ollama otherwise. It returns nil (keyword search only) when no endpoint is
// configured or Temporal is unavailable.
func wireEmbeddings(ctx context.Context, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) (*embedding.Service, error) {
	if !cfg.Embed.Enabled() || tc == nil {
		log.Info("semantic search off: no EMBED_*_URL or no Temporal")
		return nil, nil
	}
	// The hub embeds only search queries itself (one short call); task
	// vectors come from the Temporal workflow (gpu-box worker, else the CPU).
	qc, err := embedding.NewClient(cfg.Embed.Model, log.Named("embed"),
		embedding.Endpoint{Name: "gpu-box", URL: cfg.Embed.PrimaryURL, Token: cfg.Embed.PrimaryToken, Timeout: 2 * time.Second},
		embedding.Endpoint{Name: "cpu", URL: cfg.Embed.FallbackURL, Token: cfg.Embed.FallbackToken, Timeout: 3 * time.Second},
	)
	if err != nil {
		return nil, err
	}
	store := embedding.NewStore(ses.Collection("taskEmbeddings"))
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure embedding indexes: %w", err)
	}
	svc, err := embedding.NewService(qc, store, log.Named("embed"))
	if err != nil {
		return nil, err
	}
	log.Info("semantic search on", zap.String("model", cfg.Embed.Model), zap.Bool("gpu-box", cfg.Embed.PrimaryURL != ""))
	return svc, nil
}
