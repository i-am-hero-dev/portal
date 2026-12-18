// Package main is the entry point for the database migration runner.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func main() {
	utc.MustSetUTC()

	log := zap.Must(zap.NewDevelopment())
	defer func() { _ = log.Sync() }()

	if err := run(log); err != nil {
		log.Error("seed failed", zap.Error(err))
		os.Exit(1) //nolint:gocritic // intentional exit after defer
	}
}

func run(log *zap.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx := context.Background()

	session := mg.NewSessionBuilder(cfg.Mongo.URI, cfg.Mongo.Database).
		WithAppName("iamhero-seed").
		WithLogger(log)
	if err := session.Connect(ctx); err != nil {
		return fmt.Errorf("connect to mongodb: %w", err)
	}

	runner := seed.NewRunner(log, session.Collection("migrations"))

	// MongoDB migrations
	runner.Register(migrations.Users(session))
	runner.Register(migrations.TenantIndex(session))
	runner.Register(migrations.Projects(session))
	runner.Register(migrations.Subscriptions(session))

	// Redis migration (optional — skip if connection fails)
	if client, rErr := connectRedis(ctx, cfg, log); rErr == nil {
		defer client.Close()
		runner.Register(migrations.RedisKeyPatterns(client))
	} else {
		log.Warn("redis not available, skipping redis migrations", zap.Error(rErr))
	}

	// User profile fields (no-op — documents new fields on schemaless MongoDB)
	runner.Register(migrations.UserProfileFields())

	// Project keys backfill + task collection indexes
	runner.Register(migrations.ProjectKeys(session))
	runner.Register(migrations.Tasks(session))
	runner.Register(migrations.TaskTypePriority(session))
	runner.Register(migrations.ProjectStatusWorkflow(session))
	runner.Register(migrations.TaskSubtasks(session))
	runner.Register(migrations.TaskStatusHistory(session))
	runner.Register(migrations.TaskComments(session))
	runner.Register(migrations.TaskReferences())

	// User lastSeenAt field (no-op — documents new field on schemaless MongoDB)
	runner.Register(migrations.LastSeenAt())

	// Stale task detection indexes + backfill lastStatusChangeAt
	runner.Register(migrations.StaleTaskFields(session))

	// links[].key backfill for "tasks sharing this link"
	runner.Register(migrations.TaskLinkKeys(session))

	// "Softhobby" vs "SOFTHOBBY": one spelling per area (projects, tokens, focus)
	runner.Register(migrations.AreaCase(session))

	// Plans and limits (HERO-260): every existing account is on the owner plan
	runner.Register(migrations.PlanOwner(session))

	// The shared demo tenant (HERO-259); the waiter rebuilds it every hour
	runner.Register(migrations.DemoTenant(session))

	// Stored secrets get a key id and a field/record binding (HERO-268).
	keys, kerr := cfg.Encrypt.Keyring()
	if kerr != nil {
		log.Warn("no keyring for stored secrets", zap.Error(kerr))
	}
	runner.Register(migrations.SealedSecrets(session, keys, log))
	// Plain tags in use become contexts before the gate refuses unknown ones (HERO-319).
	runner.Register(migrations.Contexts(session))
	// Topics become topic:, dropped tags go, disk folds into computer (HERO-319).
	runner.Register(migrations.ContextCleanup(session))
	// Old audit snapshots lose their sealed OAuth tokens (HERO-354).
	runner.Register(migrations.AuditStripTokens(session))
	// The owner's own accounts get the advanced request-rate level.
	runner.Register(migrations.RateTierOwner(session, cfg.Feedback.AdminEmails(), log))
	// Every user gets a personal tenant record, no tenantID changes.
	runner.Register(migrations.PersonalTenants(session, log))
	// Open tier split questions of closed tasks and tasks with subtasks are moot.
	runner.Register(migrations.MootSplitQuestions(session, log))

	if err := runner.Run(ctx); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	log.Info("migrations completed successfully")
	return nil
}

func connectRedis(ctx context.Context, cfg *config.Config, log *zap.Logger) (*redis.Client, error) {
	opts, err := redis.ParseURL(cfg.Redis.URI)
	if err != nil {
		return nil, fmt.Errorf("parse redis uri: %w", err)
	}
	client := redis.NewClient(opts)
	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	// Address only: the URI may carry the password (HERO-363).
	log.Info("redis connected", zap.String("addr", opts.Addr))
	return client, nil
}
