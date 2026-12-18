package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/errx"
)

// SetRunDefaults enables the projects' run defaults (HERO-196).
func (h *Handler) SetRunDefaults(d *service.RunDefaults) { h.defaults = d }

// setDefaults saves a project's default mode, machine and repo and its
// auto-merge opt-in; an empty choice for all of them removes the row.
func (h *Handler) setDefaults(c fiber.Ctx) error {
	if h.defaults == nil {
		return errx.NotFound("run defaults are not enabled")
	}
	d := views.PageData{Notice: "Run defaults saved."}
	autoMerge, err := checkboxValue(c.FormValue("automerge"))
	if err == nil {
		err = h.defaults.Set(c.Context(), c.FormValue("project"), c.FormValue("mode"), c.FormValue("runner"), c.FormValue("repo"), autoMerge, c.FormValue("checks"), c.FormValue("pipeline"))
	}
	if err != nil {
		var xe *errx.Error
		if !errors.As(err, &xe) {
			return err
		}
		d = views.PageData{DefaultsErr: err.Error()}
	}
	d.DefaultsProject = c.FormValue("project")
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// clearDefaults removes a project's run defaults (the row's Remove).
func (h *Handler) clearDefaults(c fiber.Ctx) error {
	if h.defaults == nil {
		return errx.NotFound("run defaults are not enabled")
	}
	if err := h.defaults.Clear(c.Context(), c.Params("key")); err != nil {
		return err
	}
	d := views.PageData{Notice: "Run defaults removed."}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// checkboxValue reads a checkbox: absent is off, "on" is on. Any other value
// is refused rather than guessed: this box turns on merging without a person.
func checkboxValue(v string) (bool, error) {
	switch v {
	case "":
		return false, nil
	case "on":
		return true, nil
	}
	return false, errx.Validation("unknown value for auto-merge: " + v)
}
