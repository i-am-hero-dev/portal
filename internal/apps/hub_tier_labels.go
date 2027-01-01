package apps

import (
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/tierlabel"
)

// tierLabels asks the waiter to label pull requests; only where it merges them.
func tierLabels(tc client.Client, cfg *config.Config) *tierlabel.Starter {
	return &tierlabel.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}
}
