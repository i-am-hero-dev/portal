// Package apps — hub_wire_embed.go wires semantic task search (HERO-104).
package apps

import (
	"context"
	"fmt"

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
	// The hub never embeds: task vectors and search queries are embedded
	// by Temporal workflows (gpu-box worker, else the waiter's CPU).
	store := embedding.NewStore(ses.Collection("taskEmbeddings"))
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure embedding indexes: %w", err)
	}
	svc, err := embedding.NewService(store, log.Named("embed"))
	if err != nil {
		return nil, err
	}
	log.Info("semantic search on", zap.String("model", cfg.Embed.Model), zap.Bool("gpu-box", cfg.Embed.PrimaryURL != ""))
	return svc, nil
}

// wireSemantic builds the meaning part of search: stored rankings only, a
// miss starts the waiter's SemanticSearch workflow. Nil (keywords only)
// when embeddings are off or Temporal is unavailable; a failed index setup
// is logged and also leaves it off, search still answers by words.
func wireSemantic(ctx context.Context, tc client.Client, ses *mg.Session, cfg *config.Config, tasks embedding.TaskLoader, log *zap.Logger) *embedding.Semantic {
	if !cfg.Embed.Enabled() || tc == nil {
		return nil
	}
	cache := embedding.NewSemanticCache(ses.Collection("searchSemantic"))
	if err := cache.EnsureIndexes(ctx); err != nil {
		log.Warn("semantic search off: cache indexes", zap.Error(err))
		return nil
	}
	return embedding.NewSemantic(cache, tasks, tc, cfg.Temporal.TaskQueue, cfg.Embed.Model, log.Named("semantic"))
}
