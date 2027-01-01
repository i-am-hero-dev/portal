package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/errx"
)

// setDefaultLogin asks a runner to make one of its reported Claude profiles
// its default login. The runner applies it on its machine with its next
// hello (a few seconds); the page says it is requested and shows the new
// default once the runner reports it.
func (h *Handler) setDefaultLogin(c fiber.Ctx) error {
	var d views.PageData
	if err := h.svc.RequestDefault(c.Context(), c.Params("id"), c.FormValue("profile")); err != nil {
		var xe *errx.Error
		if !errors.As(err, &xe) {
			return err
		}
		// Shown in the runner's row, where the button was: the page is long
		// and a notice at its top would be out of sight.
		d = views.PageData{RowNote: "Default login not changed: " + err.Error(), RowNoteRunner: c.Params("id")}
	}
	if err := h.data(c, &d); err != nil {
		return err
	}
	// A runner that is not in the owner's list has no row to show it in.
	if d.RowNote != "" && !hasRunner(d.Runners, d.RowNoteRunner) {
		d.Notice, d.RowNote = d.RowNote, ""
	}
	return renderHTML(c, views.RunnersPanel(d))
}

func hasRunner(rs []*model.Runner, id string) bool {
	for _, r := range rs {
		if r.ID.Hex() == id {
			return true
		}
	}
	return false
}
