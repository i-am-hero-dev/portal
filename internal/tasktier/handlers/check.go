package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/views"
)

// The editor checks the text while the owner types: after a short pause the
// textarea posts to these routes and gets back only the issue list. They use
// the same tasktier.ParseYAML that Save uses, so the live check and Save can
// never disagree, and they store nothing.

// userCheck answers the check of the user's own set.
func (h *Handler) userCheck(c fiber.Ctx) error {
	return render(c, views.TierCheck(checkText(c.FormValue("text"))))
}

// projectCheck answers the check of a project's set. The project is looked
// up first only so that another tenant's project id is a 404 here as on the
// page; the text is checked the same way.
func (h *Handler) projectCheck(c fiber.Ctx) error {
	if _, err := h.project(c); err != nil {
		return err
	}
	return render(c, views.TierCheck(checkText(c.FormValue("text"))))
}

// checkText parses text into the check result the editor shows.
func checkText(text string) views.CheckView {
	set, issues := tasktier.ParseYAML([]byte(text))
	if len(issues) > 0 {
		return views.CheckView{Issues: issues}
	}
	v := views.CheckView{Tiers: len(set), Version: set.Version()}
	for _, t := range set {
		v.Reviews += len(t.Reactions)
	}
	return v
}

// withCheck fills the editor's check block for the text it opens with, so
// the page shows "valid" or the issues before anything is typed. Issues a
// save already returned stay as they are.
func withCheck(v *views.EditorView) *views.EditorView {
	if len(v.Issues) == 0 {
		v.Check = checkText(v.Text)
	} else {
		v.Check = views.CheckView{Issues: v.Issues}
	}
	return v
}
