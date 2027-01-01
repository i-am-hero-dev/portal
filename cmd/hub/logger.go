package main

import (
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/outcall"
)

// buildLogger returns the hub's logger for the configured environment.
// Production and staging get the JSON production logger at LOG_LEVEL: no
// stack traces on every warning, and DPanic does not crash the process
// (HERO-355). Anything else keeps the human-readable development logger.
//
// The logger also becomes the default of outcall, so HTTP clients built
// without a logger still write their outbound-call lines.
func buildLogger(env, level string) *zap.Logger {
	log := newLogger(env, level)
	outcall.SetDefaultLogger(log)
	return log
}

// newLogger writes to stderr, or to the outputs a test names.
func newLogger(env, level string, outputs ...string) *zap.Logger {
	if env != "production" && env != "staging" {
		return zap.Must(zap.NewDevelopment())
	}
	cfg := zap.NewProductionConfig()
	if len(outputs) > 0 {
		cfg.OutputPaths = outputs
	}
	var lvl zapcore.Level
	// An unknown LOG_LEVEL keeps zap's production default (info) instead of
	// stopping the hub from starting.
	if err := lvl.UnmarshalText([]byte(level)); err == nil {
		cfg.Level = zap.NewAtomicLevelAt(lvl)
	}
	cfg.Sampling = nil // sampled below, except the lines that are counted
	return zap.Must(cfg.Build(zap.WrapCore(sampled)))
}

// sampledCore is zap's production sampling, which drops lines of one level and message in
// a burst, for every logger but the access log of the runner routes.
type sampledCore struct{ all, some zapcore.Core }

func sampled(core zapcore.Core) zapcore.Core {
	return sampledCore{all: core, some: zapcore.NewSamplerWithOptions(core, time.Second, 100, 100)}
}

func (s sampledCore) Enabled(l zapcore.Level) bool { return s.all.Enabled(l) }

func (s sampledCore) With(f []zapcore.Field) zapcore.Core {
	return sampledCore{all: s.all.With(f), some: s.some.With(f)}
}

func (s sampledCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if strings.HasSuffix(e.LoggerName, fiberzap.RunnerLog) {
		return s.all.Check(e, ce)
	}
	return s.some.Check(e, ce)
}

func (s sampledCore) Write(e zapcore.Entry, f []zapcore.Field) error { return s.all.Write(e, f) }
func (s sampledCore) Sync() error                                    { return s.all.Sync() }
