// Package main is the gpu-box embedding worker (HERO-104, deployed by HERO-105).
//
// It polls one Temporal task queue (default iamhero-embed-gpu) and turns task
// text into bge-m3 vectors with a model on the same machine. It needs no Mongo
// and no app secrets: the prod waiter stores the vectors. When this worker is
// down or busy, the workflow moves the batch to the prod CPU after a minute.
//
// Env: TEMPORAL_HOST (host:port), TEMPORAL_NAMESPACE (default iamhero),
// EMBED_URL (OpenAI-compatible base URL, e.g. http://127.0.0.1:11434),
// EMBED_MODEL (default bge-m3), EMBED_TOKEN (optional), TASK_QUEUE (optional).
package main

import (
	"os"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/embedding"
	embedtemporal "iamhero.dev/internal/embedding/temporal"
	"iamhero.dev/pkg/temporaltrace"
	"iamhero.dev/pkg/temporalzap"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log := zap.Must(zap.NewProduction())
	defer func() { _ = log.Sync() }()

	host, url := os.Getenv("TEMPORAL_HOST"), os.Getenv("EMBED_URL")
	if host == "" || url == "" {
		log.Fatal("TEMPORAL_HOST and EMBED_URL are required") //nolint:gocritic // Fatal syncs before exit
	}
	emb, err := embedding.NewClient(env("EMBED_MODEL", "bge-m3"), log,
		embedding.Endpoint{Name: "local", URL: url, Token: os.Getenv("EMBED_TOKEN"), Timeout: 90 * time.Second})
	if err != nil {
		log.Fatal("embedding client", zap.Error(err))
	}
	c, err := client.Dial(client.Options{
		HostPort:           host,
		Namespace:          env("TEMPORAL_NAMESPACE", "iamhero"),
		Logger:             temporalzap.New(log),
		ContextPropagators: temporaltrace.ClientPropagators(),
	})
	if err != nil {
		log.Fatal("connect to Temporal", zap.Error(err)) //nolint:gocritic // Fatal exits; nothing to clean up yet
	}
	defer c.Close()

	queue := env("TASK_QUEUE", embedtemporal.QueueGPU)
	w := worker.New(c, queue, worker.Options{MaxConcurrentActivityExecutionSize: 2, Interceptors: temporaltrace.WorkerInterceptors(log)})
	embedtemporal.RegisterEmbed(w, emb)
	log.Info("embed worker started", zap.String("queue", queue), zap.String("model", emb.Model()))
	if err := w.Run(worker.InterruptCh()); err != nil {
		log.Error("worker stopped", zap.Error(err))
		os.Exit(1)
	}
}
