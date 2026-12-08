package view

import (
	"regexp"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
)

// taskKeyRe is the shape of a task key; pkg/markdown links keys found in
// descriptions and comments to /t/<KEY>.
var taskKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,6}$`)

// RegisterKeyRoute registers GET /t/:key, the stable link to a task by its
// key ("/t/HERO-12"). It redirects to the task page; keys outside the
// caller's tenant (or token areas) are not found, like any other lookup.
func (h *Handler) RegisterKeyRoute(r fiber.Router) {
	r.Get("/t/:key", h.byKey)
}

func (h *Handler) byKey(c fiber.Ctx) error {
	key := c.Params("key")
	if !taskKeyRe.MatchString(key) {
		return task.ErrTaskNotFound
	}
	t, err := h.svc.GetByKey(c.Context(), key)
	if err != nil {
		return err
	}
	// The id is an ObjectID from storage, so the path is safe to build.
	return c.Redirect().Status(fiber.StatusSeeOther).To("/tasks/" + t.ID.Hex())
}
