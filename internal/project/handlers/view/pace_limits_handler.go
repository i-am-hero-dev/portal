package view

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/project/views"
	"iamhero.dev/pkg/errx"
)

// PaceLimitSetter stores the limits of a project's pace card.
type PaceLimitSetter interface {
	SetPaceLimits(ctx context.Context, projectID string, repairsPct, takenBack int) error
}

// WithPaceLimits turns on the pace limits page.
func (h *Handler) WithPaceLimits(s PaceLimitSetter) *Handler {
	h.pace = s
	return h
}

// registerPaceRoutes registers the page; without a setter it is not offered.
func (h *Handler) registerPaceRoutes(r fiber.Router) {
	if h.pace == nil {
		return
	}
	r.Get("/projects/:id/settings/pace", h.pacePage)
	r.Post("/projects/:id/settings/pace", h.savePace)
}

func (h *Handler) paceView(c fiber.Ctx) (views.PaceLimitsView, error) {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return views.PaceLimitsView{}, err
	}
	v := views.PaceLimitsView{ProjectID: p.ID.Hex(), ProjectName: p.Name}
	if n := p.Settings.PaceRepairsPct; n > 0 {
		v.RepairsPct = strconv.Itoa(n)
	}
	if n := p.Settings.PaceTakenBack; n > 0 {
		v.TakenBack = strconv.Itoa(n)
	}
	return v, nil
}

func (h *Handler) pacePage(c fiber.Ctx) error {
	v, err := h.paceView(c)
	if err != nil {
		return err
	}
	return renderTempl(c, views.PaceLimitsPage(v))
}

// wholeOrEmpty reads a field: "" is 0, the default; ok is false for anything
// that is not a whole number of at least 1.
func wholeOrEmpty(raw string) (n int, ok bool) {
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	return n, err == nil && n >= 1
}

// savePace stores both limits and answers with the form again: a bad value is
// shown above the fields, with what the owner typed kept in them.
func (h *Handler) savePace(c fiber.Ctx) error {
	v, err := h.paceView(c)
	if err != nil {
		return err
	}
	v.RepairsPct, v.TakenBack = strings.TrimSpace(c.FormValue("repairs")), strings.TrimSpace(c.FormValue("takenBack"))
	repairs, okR := wholeOrEmpty(v.RepairsPct)
	back, okB := wholeOrEmpty(v.TakenBack)
	if !okR || !okB {
		v.Error = "Taken back: enter a whole number of at least 1, or leave it empty for the default"
		if !okR {
			v.Error = "Repairs: enter a whole number of at least 1, or leave it empty for the default"
		}
		return renderTempl(c, views.PaceLimitsForm(v))
	}
	if err := h.pace.SetPaceLimits(c.Context(), v.ProjectID, repairs, back); err != nil {
		var xe *errx.Error
		if errors.As(err, &xe) && xe.Kind() == errx.KindValidation {
			v.Error = xe.Error()
			return renderTempl(c, views.PaceLimitsForm(v))
		}
		return err
	}
	v.Saved = true
	return renderTempl(c, views.PaceLimitsForm(v))
}
