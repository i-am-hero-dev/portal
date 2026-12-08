package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/errx"
)

// panel re-renders the runners panel (the poll while a removal waits).
func (h *Handler) panel(c fiber.Ctx) error {
	// project= comes from the run defaults form's project select: the panel
	// comes back with that project's saved defaults in the form (HERO-276).
	// It is only compared to the user's project keys, never shown as given.
	d := views.PageData{DefaultsProject: c.Query("project")}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// removeFolder asks the runner to remove a run folder it reported
// (HERO-178). The runner decides with the CLI's rules; a refusal it
// reports shows next to the folder.
func (h *Handler) removeFolder(c fiber.Ctx) error {
	path, discard := c.FormValue("path"), c.FormValue("discard") == "1"
	d := views.PageData{Notice: "Asked the runner to remove the folder; the result shows here in a few seconds."}
	if err := h.svc.RequestRemove(c.Context(), c.Params("id"), path, discard); err != nil {
		var xe *errx.Error
		if !errors.As(err, &xe) {
			return err
		}
		d = views.PageData{Notice: "Not removed: " + err.Error()}
	}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}
