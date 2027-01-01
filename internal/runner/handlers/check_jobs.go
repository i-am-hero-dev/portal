package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// RulesJobs gives code-rules check jobs to machines.
type RulesJobs interface {
	Lease(ctx context.Context, rn *model.Runner, wait time.Duration, current rulescheck.Current) (*rulescheck.Job, error)
	Report(ctx context.Context, rn *model.Runner, id string, r *proto.RulesReport) error
}

var _ RulesJobs = (*rulescheck.Service)(nil)

// SetRulesJobs turns the endpoints of code-rules checks on. Call it before
// RegisterPublicRoutes.
func (h *Handler) SetRulesJobs(s RulesJobs) { h.rules = s }

func (h *Handler) registerRulesAPI(api fiber.Router) {
	if h.rules == nil {
		return
	}
	api.Post("/checks/lease", h.leaseRules)
	api.Post("/checks/:id/report", h.reportRules)
}

func (h *Handler) leaseRules(c fiber.Ctx) error {
	token := strings.TrimSpace(strings.TrimPrefix(c.Get(fiber.HeaderAuthorization), "Bearer "))
	current := func(ctx context.Context) (*model.Runner, error) { return h.svc.Authenticate(ctx, token) }
	j, err := h.rules.Lease(c.Context(), FromContext(c.Context()), h.leaseWait, current)
	if errors.Is(err, rulescheck.ErrNoJob) {
		return c.SendStatus(fiber.StatusNoContent)
	}
	if err != nil {
		return fmt.Errorf("lease a code-rules check: %w", err)
	}
	return c.JSON(proto.RulesJob{ID: j.ID.Hex(), Lease: j.Lease, Repo: j.Repo, Number: j.Number, Head: j.Head, Base: j.Base, LimitSeconds: int(proto.RulesTime.Seconds())})
}

func (h *Handler) reportRules(c fiber.Ctx) error {
	var in proto.RulesReport
	if err := c.Bind().JSON(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.rules.Report(c.Context(), FromContext(c.Context()), c.Params("id"), &in); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
