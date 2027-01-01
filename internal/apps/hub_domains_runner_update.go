package apps

import (
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/attachment"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/releasestore"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/mg"
)

// wireRunnerUpdates offers runners newer releases from the R2 bucket
// (`make runner-release` publishes them there). Without R2 (the open-source
// build) runners are updated by hand and the hub offers nothing.
func wireRunnerUpdates(cfg *config.Config, ses *mg.Session, h *runnerhandlers.Handler, log *zap.Logger) error {
	if !cfg.R2.Enabled() {
		log.Info("runner self-update off: R2 not configured")
		return nil
	}
	r2, err := attachment.NewR2(cfg.R2.Endpoint, cfg.R2.Bucket, cfg.R2.AccessKeyID, cfg.R2.SecretKey)
	if err != nil {
		return fmt.Errorf("runner updates r2: %w", err)
	}
	h.SetUpdates(runnersvc.NewUpdates(r2, releasestore.New(ses), log.Named("runner-updates")))
	return nil
}
