package apps

import (
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assignnotify"
)

// wireAssignNotify gives the assignee watcher its sender: a Temporal workflow
// in the waiter that pushes to the assignee's devices. Without Temporal there
// is nothing to send with, and the watcher stays silent.
func wireAssignNotify(w *assignnotify.Watcher, tc client.Client, cfg *config.Config, log *zap.Logger) {
	if tc == nil {
		log.Info("assignee notices off: no Temporal client")
		return
	}
	w.Use(assignnotify.NewTemporalStarter(tc, cfg.Temporal.TaskQueue))
}
