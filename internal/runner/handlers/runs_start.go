package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

func (h *Handler) startTest(c fiber.Ctx) error    { return h.startMode(c, model.ModeTest) }
func (h *Handler) startAuto(c fiber.Ctx) error    { return h.startMode(c, model.ModeAuto) }
func (h *Handler) startHandsOn(c fiber.Ctx) error { return h.startMode(c, model.ModeHandsOn) }

// startMode starts a run in mode on the machine picked in the form
// ("runner": a runner id, empty = any machine). A machine that is not one
// of the owner's paired runners is refused with the reason.
func (h *Handler) startMode(c fiber.Ctx, mode string) error {
	if err := denyScopedRuns(c.Context()); err != nil {
		return err
	}
	if h.runs == nil {
		return runner.ErrNoWorkflows
	}
	var pin *bson.ObjectID
	raw, profile, perr := pickedMachineAndLogin(c)
	if perr != nil {
		return h.renderRuns(c, perr.Error())
	}
	if raw != "" {
		rn, err := h.ownRunner(c.Context(), raw)
		if err != nil {
			return h.renderRuns(c, err.Error())
		}
		// A run pinned to a machine that cannot do the mode would wait for
		// the lease timeout: refuse now (HERO-214).
		if !rn.CanDo(mode) {
			return h.renderRuns(c, "that machine cannot do "+mode+" runs (it reports: "+strings.Join(rn.Status.Modes, ", ")+")")
		}
		pin = &rn.ID
		if cerr := checkLogin(rn, profile); cerr != nil {
			return h.renderRuns(c, cerr.Error())
		}
	}
	danger, err := h.dangerChoice(c)
	if err != nil {
		return err
	}
	return h.startRun(c, func(ctx context.Context, taskID string) (*model.Run, error) {
		return h.runs.StartOn(ctx, taskID, mode, pin, profile, danger)
	})
}

// ownRunner checks that raw is a runner of the tenant that is not revoked.
func (h *Handler) ownRunner(ctx context.Context, raw string) (*model.Runner, error) {
	rs, err := h.svc.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.ID.Hex() == raw && r.RevokedAt == nil {
			return r, nil
		}
	}
	return nil, errx.Validation("that machine is not one of your paired runners")
}
