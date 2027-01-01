package web

import (
	"context"

	"iamhero.dev/pkg/logctx"
)

// LimitWarnings gives the one-line warnings about Claude profiles that are
// forecast to run out of their weekly limit before it resets. Each line is
// plain text worded as an estimate; the page escapes it.
type LimitWarnings interface {
	Lines(ctx context.Context) ([]string, error)
}

// WithLimitWarnings shows those warnings in Today.
func WithLimitWarnings(l LimitWarnings) HandlerOption {
	return func(h *Handler) { h.limitWarns = l }
}

// limitWarnLines is the warnings, or nothing when off or failing: a broken
// forecast must not break Today.
func (h *Handler) limitWarnLines(ctx context.Context) []string {
	if h.limitWarns == nil {
		return nil
	}
	ls, err := h.limitWarns.Lines(ctx)
	if err != nil {
		logctx.L(ctx, h.log).Warn("limit warnings for Today")
		return nil
	}
	return ls
}
