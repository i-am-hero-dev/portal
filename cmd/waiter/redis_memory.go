// Package main — redis_memory.go registers the every-minute alarm of the Redis memory.
package main

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/redisalarm"
	"iamhero.dev/pkg/redismem"
)

func wireRedisAlarm(ctx context.Context, w worker.Worker, c client.Client, taskQueue string, rdb redismem.Client, log *zap.Logger) {
	redisalarm.Register(w, rdb, log.Named("redis"))
	if err := redisalarm.EnsureSchedule(ctx, c, taskQueue); err != nil {
		log.Fatal("failed to schedule the redis memory alarm", zap.Error(err))
	}
}
