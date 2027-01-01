package apps

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	pacetemporal "iamhero.dev/internal/pace/temporal"
)

// paceAfterMarker has the pace of the tenant's projects counted after a marker of its
// production; nil without Temporal.
func paceAfterMarker(tc client.Client, cfg *config.Config, log *zap.Logger) func(ctx context.Context) {
	if tc == nil {
		return nil
	}
	return pacetemporal.NewStarter(tc, cfg.Temporal.TaskQueue).AfterMarker(log.Named("pace"))
}
