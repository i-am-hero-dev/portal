// Package apps — hub_domains_prodchecks.go wires @prod scenario checks (HERO-145).
package apps

import (
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/task/prodcheck"
	tasksvc "iamhero.dev/internal/task/service"
)

// wireProdChecks lets the task service start the check workflow in the
// waiter. Without Temporal the checks stay off and say so on demand.
func wireProdChecks(tasks *tasksvc.TaskService, ents *entitlements.Service, tc client.Client, cfg *config.Config, log *zap.Logger) {
	if tc == nil {
		log.Info("prod checks off: no Temporal client")
		return
	}
	// Every run counts against the plan's daily prod-check allowance (HERO-260).
	tasks.SetProdChecks(prodcheck.Counted{Inner: prodcheck.NewStarter(tc, cfg.Temporal.TaskQueue), Plan: ents})
}
