package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/formbase"
)

// update saves the edit page. Its form holds the title, the description, the
// type and the priority, and an agent may have changed one of them while it was
// open, so only the fields the person changed are written. One that both changed
// is refused, nothing is saved.
func (h *Handler) update(c fiber.Ctx) error {
	args := c.Request().PostArgs()
	t, err := task.UpdateCompared(c.Context(), h.svc, c.Params("id"), func(t *model.Task) (*task.UpdateInput, error) {
		item := views.FromModel(t)
		edits, conflict := formbase.Changed(views.EditFields(&item), func(name string) (string, bool) {
			return c.FormValue(name), args.Has(name)
		})
		if conflict != "" {
			return nil, errx.Conflict("the " + conflict + " changed since you opened this form; copy your text, reload and edit again")
		}
		if len(edits) == 0 {
			return nil, nil
		}
		return &task.UpdateInput{
			Title: edits["title"], Description: edits["description"], Type: edits["type"], Priority: edits["priority"],
		}, nil
	})
	if err != nil {
		return err
	}
	c.Set("HX-Redirect", "/tasks/"+t.ID.Hex())
	return c.SendStatus(fiber.StatusOK)
}
