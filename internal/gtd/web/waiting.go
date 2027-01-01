// Package web — waiting.go puts agent runs that wait for the owner (a
// hands-on agent asking a question, HERO-159) into the review's "To check"
// block and the sidebar badge (HERO-160).
package web

import (
	"context"

	"iamhero.dev/pkg/logctx"
)

// WaitingRun is a task whose agent run waits for the owner.
type WaitingRun struct {
	TaskKey, Title, Machine string
}

// WaitingRuns lists the tenant's runs in state "waiting for you".
type WaitingRuns interface {
	Waiting(ctx context.Context) ([]WaitingRun, error)
}

// WithWaitingRuns enables waiting runs in To check and the badge.
func WithWaitingRuns(w WaitingRuns) HandlerOption {
	return func(h *Handler) { h.waiting = w }
}

// waitingRuns is the list, or nothing when disabled or failing (a broken
// runner store must not break the review page).
func (h *Handler) waitingRuns(ctx context.Context) []WaitingRun {
	if h.waiting == nil {
		return nil
	}
	rs, err := h.waiting.Waiting(ctx)
	if err != nil {
		logctx.L(ctx, h.log).Warn("waiting runs for the review")
		return nil
	}
	return rs
}
