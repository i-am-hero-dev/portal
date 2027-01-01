// Package logctxtest helps a test prove that what it runs logs with a trace.
package logctxtest

import (
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Logger returns a logger that fails the test for every line without a
// trace_id. Give it to the code under test and call that with a traced
// context (logctx.New), as a request does.
func Logger(t testing.TB) *zap.Logger {
	t.Helper()
	return zap.New(&core{t: t})
}

type core struct {
	t      testing.TB
	traced bool
}

func hasTrace(fields []zapcore.Field) bool {
	for _, f := range fields {
		if f.Key == "trace_id" && f.String != "" {
			return true
		}
	}
	return false
}

func (c *core) Enabled(zapcore.Level) bool { return true }

func (c *core) With(fields []zapcore.Field) zapcore.Core {
	return &core{t: c.t, traced: c.traced || hasTrace(fields)}
}

func (c *core) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry { //nolint:gocritic // the zapcore.Core signature
	return ce.AddCore(e, c)
}

func (c *core) Write(e zapcore.Entry, fields []zapcore.Field) error { //nolint:gocritic // the zapcore.Core signature
	if !c.traced && !hasTrace(fields) {
		c.t.Errorf("log line %q has no trace_id: log through logctx.L(ctx, log)", e.Message)
	}
	return nil
}

func (c *core) Sync() error { return nil }
