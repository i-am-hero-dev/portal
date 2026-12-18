// Package main — logger.go provides environment-aware logger construction
// for the waiter binary. Uses production logger in production/staging
// environments and development logger otherwise.
package main

import "go.uber.org/zap"

// buildLogger creates an environment-aware zap logger. Production and staging
// environments use the production preset (JSON, info level); development and
// test environments use the development preset (console, debug level).
func buildLogger(env string) *zap.Logger {
	if env == "production" || env == "staging" {
		return zap.Must(zap.NewProduction())
	}
	return zap.Must(zap.NewDevelopment())
}
