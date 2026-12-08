// Package temporalzap provides a Temporal SDK logger backed by zap.Logger.
// This adapter converts Temporal's key-value pair logging style to zap structured fields.
package temporalzap

import "go.uber.org/zap"

// Logger wraps zap.Logger for the Temporal SDK log.Logger interface.
type Logger struct {
	log *zap.Logger
}

// New creates a new Temporal-compatible logger wrapping the given zap.Logger.
func New(log *zap.Logger) *Logger {
	return &Logger{log: log.Named("temporal")}
}

// Debug logs a debug message with key-value pairs.
func (l *Logger) Debug(msg string, keyvals ...any) {
	l.log.Debug(msg, toZapFields(keyvals)...)
}

// Info logs an info message with key-value pairs.
func (l *Logger) Info(msg string, keyvals ...any) {
	l.log.Info(msg, toZapFields(keyvals)...)
}

// Warn logs a warning message with key-value pairs.
func (l *Logger) Warn(msg string, keyvals ...any) {
	l.log.Warn(msg, toZapFields(keyvals)...)
}

// Error logs an error message with key-value pairs.
func (l *Logger) Error(msg string, keyvals ...any) {
	l.log.Error(msg, toZapFields(keyvals)...)
}

// toZapFields converts Temporal's alternating key-value pairs to zap.Fields.
func toZapFields(keyvals []any) []zap.Field {
	fields := make([]zap.Field, 0, len(keyvals)/2)
	for i := 0; i+1 < len(keyvals); i += 2 {
		if key, ok := keyvals[i].(string); ok {
			fields = append(fields, zap.Any(key, keyvals[i+1]))
		}
	}
	return fields
}
