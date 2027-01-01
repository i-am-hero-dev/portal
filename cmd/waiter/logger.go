// Package main — logger.go provides environment-aware logger construction
// for the waiter binary. Uses production logger in production/staging
// environments and development logger otherwise.
package main

import (
	"go.uber.org/zap"

	"iamhero.dev/pkg/outcall"
)

// buildLogger creates an environment-aware zap logger. Production and staging
// environments use the production preset (JSON, info level); development and
// test environments use the development preset (console, debug level). The
// logger also becomes the default of outcall, so HTTP clients built without a
// logger still write their outbound-call lines.
func buildLogger(env string) *zap.Logger {
	log := zap.Must(zap.NewDevelopment())
	if env == "production" || env == "staging" {
		log = zap.Must(zap.NewProduction())
	}
	outcall.SetDefaultLogger(log)
	return log
}
