package handlers

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

// RepairStarts answers the start handshake of conflict-repair runs (repair service).
type RepairStarts interface {
	Start(ctx context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64) (string, error)
	Fail(ctx context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64, reason string) (string, error)
}

// SetRepair wires the start handshake of repair runs. Without it the endpoints answer
// not found: no repair run is made either.
func (h *Handler) SetRepair(r RepairStarts) { h.repair = r }

// registerRepairAPI adds the start handshake of repair runs to the runner-token group.
func (h *Handler) registerRepairAPI(api fiber.Router) {
	api.Post("/runs/:id/repair/start", h.repairStart)
	api.Post("/runs/:id/repair/end", h.repairEnd)
}

// repairStart: may the run start its agent now? Tenant and runner come from the token,
// the epoch from the lease header; nothing in the body counts.
func (h *Handler) repairStart(c fiber.Ctx) error {
	tenantID, runID, runnerID, epoch, err := h.repairLease(c)
	if err != nil {
		return err
	}
	answer, err := h.repair.Start(c.Context(), tenantID, runID, runnerID, epoch)
	if err != nil {
		return err
	}
	return c.JSON(proto.RepairAnswer{Answer: answer})
}

// repairEnd stores that the run ended without a delivery and hands its task over.
func (h *Handler) repairEnd(c fiber.Ctx) error {
	tenantID, runID, runnerID, epoch, err := h.repairLease(c)
	if err != nil {
		return err
	}
	var req proto.RepairEnd
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 300 {
		return errx.Validation("a reason of 1 to 300 characters is required")
	}
	answer, err := h.repair.Fail(c.Context(), tenantID, runID, runnerID, epoch, reason)
	if err != nil {
		return err
	}
	return c.JSON(proto.RepairAnswer{Answer: answer})
}

// repairLease reads who asks about which run under which lease. A request without a
// lease epoch is from a runner that cannot do repair runs.
func (h *Handler) repairLease(c fiber.Ctx) (tenantID string, runID, runnerID bson.ObjectID, epoch int64, err error) {
	noStore(c)
	if h.repair == nil {
		return "", runID, runnerID, 0, runner.ErrRunNotFound
	}
	if runID, err = bson.ObjectIDFromHex(c.Params("id")); err != nil {
		return "", runID, runnerID, 0, runner.ErrRunNotFound
	}
	epoch, ok := proto.LeaseEpoch(c.Context())
	if !ok || epoch <= 0 {
		return "", runID, runnerID, 0, errx.Validation("a repair run needs its lease epoch")
	}
	rn := FromContext(c.Context())
	return rn.TenantID, runID, rn.ID, epoch, nil
}
