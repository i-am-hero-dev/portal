// Package main — demo.go registers the hourly reset of the shared demo (HERO-259).
package main

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/demo"
	demotemporal "iamhero.dev/internal/demo/temporal"
	"iamhero.dev/pkg/mg"
)

// wireDemoReset registers the demo reset workflow and its activity and makes
// sure the hourly schedule exists. When attachments live in R2, the reset also
// deletes the objects of the demo tenant's attachments; without R2 their bytes
// are in MongoDB and go with the rows.
func wireDemoReset(w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, log *zap.Logger) error {
	var blobs demo.Blobs
	if cfg.R2.Enabled() {
		r2, err := attachment.NewR2(cfg.R2.Endpoint, cfg.R2.Bucket, cfg.R2.AccessKeyID, cfg.R2.SecretKey)
		if err != nil {
			return fmt.Errorf("init r2 for demo reset: %w", err)
		}
		blobs = r2
	}
	resetter, err := demo.New(ses, blobs, log.Named("demo"))
	if err != nil {
		return fmt.Errorf("init demo resetter: %w", err)
	}
	demotemporal.Register(w, resetter)
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := demotemporal.EnsureSchedule(sctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	log.Info("demo reset registered (hourly, top of the UTC hour)")
	return nil
}
