package outcall

import (
	"sync/atomic"

	"go.uber.org/zap"
)

// std is the process-wide logger for Transports built without one. HTTP
// clients are created deep inside constructors that have no logger; the
// binary sets this once at startup instead of threading a logger through
// every constructor.
var std atomic.Pointer[zap.Logger]

// SetDefaultLogger sets the logger used by Transports with a nil Log. Call it
// once from main after the logger is built.
func SetDefaultLogger(log *zap.Logger) { std.Store(log) }

// DefaultLogger returns the logger set by SetDefaultLogger, or a no-op one.
func DefaultLogger() *zap.Logger {
	if l := std.Load(); l != nil {
		return l
	}
	return zap.NewNop()
}
