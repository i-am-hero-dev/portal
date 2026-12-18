package main

import (
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// buildLogger returns the hub's logger for the configured environment.
// Production and staging get the JSON production logger at LOG_LEVEL: no
// stack traces on every warning, and DPanic does not crash the process
// (HERO-355). Anything else keeps the human-readable development logger.
func buildLogger(env, level string) *zap.Logger {
	if env != "production" && env != "staging" {
		return zap.Must(zap.NewDevelopment())
	}
	cfg := zap.NewProductionConfig()
	var lvl zapcore.Level
	// An unknown LOG_LEVEL keeps zap's production default (info) instead of
	// stopping the hub from starting.
	if err := lvl.UnmarshalText([]byte(level)); err == nil {
		cfg.Level = zap.NewAtomicLevelAt(lvl)
	}
	return zap.Must(cfg.Build())
}
