package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/model"
)

// AsRunner is ctx of a request that the runner rn authenticated.
func AsRunner(ctx context.Context, rn *model.Runner) context.Context {
	return context.WithValue(ctx, runnerCtxKey{}, rn)
}

// RegisterRepairAPI serves the repair routes without the runner's authentication.
func (h *Handler) RegisterRepairAPI(r fiber.Router) { h.registerRepairAPI(r) }
