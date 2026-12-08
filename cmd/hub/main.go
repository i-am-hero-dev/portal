// Package main is the entry point for the hub HTTP server.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func main() {
	utc.MustSetUTC()

	// Use development logger for MVP — debug level with human-readable output.
	// TODO: switch to env-aware logger after config load (zap.NewProduction in production).
	log := zap.Must(zap.NewDevelopment())

	if err := run(log); err != nil {
		log.Error("fatal error", zap.Error(err))
		_ = log.Sync()
		os.Exit(1)
	}
	_ = log.Sync()
}

// run contains the hub startup, serve, and shutdown logic.
// Returning an error signals a fatal condition to main().
func run(log *zap.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx := context.Background()

	mongoSession := mg.NewSessionBuilder(cfg.Mongo.URI, cfg.Mongo.Database).
		WithAppName("iamhero-hub").
		WithLogger(log)
	if connectErr := mongoSession.Connect(ctx); connectErr != nil {
		return fmt.Errorf("connect to mongodb: %w", connectErr)
	}

	app, err := apps.NewHub(log, cfg, mongoSession)
	if err != nil {
		return fmt.Errorf("create hub: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		addr := fmt.Sprintf(":%d", cfg.App.Port)
		log.Info("starting hub server", zap.String("addr", addr))
		errCh <- app.Listen(addr)
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		log.Info("received signal, shutting down", zap.String("signal", sig.String()))
	case listenErr := <-errCh:
		log.Error("server error", zap.Error(listenErr))
	}

	// Bounded shutdown — prevent hanging on stuck handlers or hooks.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	if shutdownErr := app.ShutdownWithContext(shutdownCtx); shutdownErr != nil {
		log.Error("shutdown error", zap.Error(shutdownErr))
	}

	// Disconnect MongoDB — release connection pool and stop background goroutines.
	disconnectCtx, disconnectCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer disconnectCancel()
	if disconnectErr := mongoSession.Client().Disconnect(disconnectCtx); disconnectErr != nil {
		log.Error("mongodb disconnect error", zap.Error(disconnectErr))
	}

	return nil
}
