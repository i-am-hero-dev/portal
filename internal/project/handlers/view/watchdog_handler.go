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

// StuckSetter stores a project's session-watchdog limit.
type StuckSetter interface {
	SetStuckAfter(ctx context.Context, projectID string, minutes int) error
}

// WithStuckSetter turns on the session watchdog settings page.
func (h *Handler) WithStuckSetter(s StuckSetter) *Handler {
	h.stuck = s
	return h
}

// RegisterWatchdogRoutes registers the settings page; without a setter it is not offered.
func (h *Handler) RegisterWatchdogRoutes(r fiber.Router) {
	if h.stuck == nil {
		return
	}
	r.Get("/projects/:id/settings/watchdog", h.watchdogPage)
	r.Post("/projects/:id/settings/watchdog", h.saveWatchdog)
}

func (h *Handler) watchdogView(c fiber.Ctx) (views.WatchdogSettingsView, error) {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return views.WatchdogSettingsView{}, err
	}
	v := views.WatchdogSettingsView{ProjectID: p.ID.Hex(), ProjectName: p.Name}
	if m := p.Settings.StuckAfterMinutes; m > 0 {
		v.Minutes = strconv.Itoa(m)
	}
	return v, nil
}

func (h *Handler) watchdogPage(c fiber.Ctx) error {
	v, err := h.watchdogView(c)
	if err != nil {
		return err
	}
	return renderTempl(c, views.WatchdogSettingsPage(v))
}

// saveWatchdog stores the limit and answers with the form again: a bad value
// is shown above the field, with what the owner typed kept in it.
func (h *Handler) saveWatchdog(c fiber.Ctx) error {
	v, err := h.watchdogView(c)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(c.FormValue("minutes"))
	minutes, convErr := 0, error(nil)
	if raw != "" {
		minutes, convErr = strconv.Atoi(raw)
	}
	if convErr == nil {
		convErr = h.stuck.SetStuckAfter(c.Context(), v.ProjectID, minutes)
	}
	v.Minutes = raw
	if convErr != nil {
		if raw != "" && minutes == 0 { // not a number
			v.Error = "Enter a whole number of minutes, or leave it empty for the default"
			return renderTempl(c, views.WatchdogForm(v))
		}
		var xe *errx.Error
		if errors.As(convErr, &xe) && xe.Kind() == errx.KindValidation {
			v.Error = xe.Error()
			return renderTempl(c, views.WatchdogForm(v))
		}
		return convErr
	}
	if minutes == 0 {
		v.Minutes = "" // 0 is the default: the field shows it empty
	}
	v.Saved = true
	return renderTempl(c, views.WatchdogForm(v))
}
