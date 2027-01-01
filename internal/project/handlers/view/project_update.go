package view

import (
	"fmt"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/formbase"
)

// update saves the edit form. The form holds every field of the project, and an
// agent may have changed one of them while it was open, so only the fields the
// owner changed are written. One that both changed is refused, nothing is saved.
func (h *Handler) update(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	edits, err := changedFields(c, p)
	if err != nil {
		return err
	}
	input := &project.UpdateInput{
		Name:        edits["name"],
		Description: edits["description"],
		Overview:    edits["overview"],
		Type:        edits["type"],
		Status:      edits["status"],
		Area:        edits["area"],
		From:        p, // the write holds only while these fields are as compared here
	}
	if v := edits["reviewEveryDays"]; v != nil {
		n, err := strconv.Atoi(*v)
		if err != nil {
			return errx.Validation("review interval must be a number")
		}
		input.ReviewEveryDays = &n
	}
	if len(edits) > 0 {
		if _, err := h.svc.Update(c.Context(), c.Params("id"), input); err != nil {
			return err
		}
	}
	c.Set("HX-Redirect", fmt.Sprintf("/projects/%s", p.ID.Hex()))
	return c.SendStatus(fiber.StatusOK)
}

// changedFields returns the values of the form that differ from what it was
// opened with (see formbase.Changed).
func changedFields(c fiber.Ctx, p *model.Project) (map[string]*string, error) {
	args := c.Request().PostArgs()
	changed, conflict := formbase.Changed(views.EditFields(p), func(name string) (string, bool) {
		return c.FormValue(name), args.Has(name)
	})
	if conflict != "" {
		return nil, errx.Conflict("the " + fieldLabel(conflict) + " changed since you opened this form; copy your text, reload and edit again")
	}
	return changed, nil
}

// fieldLabel is what the form calls a field.
func fieldLabel(name string) string {
	switch name {
	case "description":
		return "about text"
	case "reviewEveryDays":
		return "review interval"
	}
	return name
}
