package handlers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/testtrain"
)

// TestJobs gives test jobs to machines.
type TestJobs interface {
	Lease(ctx context.Context, rn *model.Runner, wait time.Duration) (*testtrain.Job, error)
	Report(ctx context.Context, rn *model.Runner, id string, r *testtrain.Report) error
}

// SetTestJobs turns the endpoints of test jobs on. Call it before
// RegisterPublicRoutes.
func (h *Handler) SetTestJobs(s TestJobs) { h.tests = s }

func (h *Handler) registerTestAPI(api fiber.Router) {
	if h.tests == nil {
		return
	}
	api.Post("/tests/lease", h.leaseTest)
	api.Post("/tests/:id/report", h.reportTest)
}

func (h *Handler) leaseTest(c fiber.Ctx) error {
	j, err := h.tests.Lease(c.Context(), FromContext(c.Context()), h.leaseWait)
	if errors.Is(err, testtrain.ErrNoJob) {
		return c.SendStatus(fiber.StatusNoContent)
	}
	if err != nil {
		return fmt.Errorf("lease a test job: %w", err)
	}
	return c.JSON(proto.TestJob{ID: j.ID.Hex(), Lease: j.Lease, Repo: j.Repo, SHA: j.SHA, Kind: j.Kind, Command: j.Command, LimitSeconds: int(j.Limit.Seconds())})
}

func (h *Handler) reportTest(c fiber.Ctx) error {
	var in proto.TestReport
	if err := c.Bind().JSON(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	err := h.tests.Report(c.Context(), FromContext(c.Context()), c.Params("id"),
		&testtrain.Report{Lease: in.Lease, State: in.State, ExitCode: in.ExitCode, Reason: in.Reason, Log: in.Log})
	if err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
