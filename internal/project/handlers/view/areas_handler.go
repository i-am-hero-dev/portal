// Package view — areas_handler.go serves the Areas page: the list of areas
// with their project counts and a rename per area.
package view

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/project/views"
)

// registerAreaRoutes mounts /areas.
func (h *Handler) registerAreaRoutes(r fiber.Router) {
	r.Get("/areas", h.areas)
	r.Post("/areas/rename", h.renameArea)
}

func (h *Handler) areas(c fiber.Ctx) error {
	list, err := h.svc.AreaCounts(c.Context())
	if err != nil {
		return err
	}
	return renderTempl(c, views.AreasPage(list, ""))
}

// renameArea renames (or merges) an area and re-renders the panel. A
// validation error goes through the hub error handler to the form
// (X-Error), like every other htmx form.
func (h *Handler) renameArea(c fiber.Ctx) error {
	from, to := strings.TrimSpace(c.FormValue("from")), strings.TrimSpace(c.FormValue("to"))
	n, err := h.svc.RenameArea(c.Context(), from, to)
	if err != nil {
		return err
	}
	list, err := h.svc.AreaCounts(c.Context())
	if err != nil {
		return err
	}
	c.Set("HX-Trigger", "gtd-changed") // the sidebar groups follow
	word := "projects"
	if n == 1 {
		word = "project"
	}
	return renderTempl(c, views.AreasPanel(list, fmt.Sprintf("%d %s moved to %s", n, word, to), from, to))
}
