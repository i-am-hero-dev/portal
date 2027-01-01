package main

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	"iamhero.dev/internal/admin/probe"
	"iamhero.dev/internal/admin/storage"
	"iamhero.dev/pkg/mg"
)

func wireAdminHealth(ctx context.Context, w worker.Worker, c client.Client, queue string, mongo *mg.Session) error {
	probe.RegisterSampler(w, probe.New(c, queue), storage.New(mongo))
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return probe.EnsureSampler(ctx, c, queue)
}
