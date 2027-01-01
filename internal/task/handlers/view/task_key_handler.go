package view

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
)

// RegisterKeyRoute registers GET /t/:key, the stable link to a task by its
// key ("/t/HERO-12"), and POST /t/:key/open, the chooser's answer. A signed-in
// person's link is looked up in all their tenants; see byKey.
func (h *Handler) RegisterKeyRoute(r fiber.Router) {
	r.Get("/t/:key", h.byKey)
	r.Post("/t/:key/open", h.openIn)
}

// WithKeyFinder lets /t/KEY look in every tenant of the signed-in person.
// Without it (or for an API token) only the current tenant is searched.
func (h *Handler) WithKeyFinder(f task.KeyFinder) *Handler {
	h.keys = f
	return h
}

// byKey opens the task a key names. For a signed-in browser session it looks
// in every tenant the person belongs to: one match in the current tenant opens
// it, one in another tenant asks first (a GET never switches), several show a
// chooser, none is a plain 404,
// the same answer as for a key that exists only in a tenant they are not in.
// A token request, or a hub without the finder, searches the current tenant.
func (h *Handler) byKey(c fiber.Ctx) error {
	key := c.Params("key")
	if !taskkey.Valid(key) {
		return task.ErrTaskNotFound
	}
	userID := authmw.GetUserIDFromSession(c)
	if h.keys == nil || userID == "" {
		return h.openInCurrent(c, key)
	}
	hits, err := h.keys.FindTask(c.Context(), userID, key)
	if err != nil {
		return err
	}
	switch len(hits) {
	case 0:
		return task.ErrTaskNotFound
	case 1:
		if hits[0].TenantID == tenantOf(c) {
			return c.Redirect().Status(fiber.StatusSeeOther).To("/tasks/" + hits[0].TaskID)
		}
		// A GET must not change the session: another page could embed this link
		// (an image, a prefetch) and flip the tenant. The switch waits for a POST.
		c.Set(fiber.HeaderCacheControl, "no-store")
		return renderTempl(c, views.KeyConfirmPage(views.NewKeyChoice(key, tenantOf(c), hits)))
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return renderTempl(c, views.KeyChoicePage(views.NewKeyChoice(key, tenantOf(c), hits)))
}

// openIn is the chooser's button: open the key in the tenant picked. The pick
// is matched against the tenants the key was found in, so a tenant the person
// does not belong to is not found, like an unknown key; the switch itself then
// runs the same membership check as POST /tenants/switch.
func (h *Handler) openIn(c fiber.Ctx) error {
	key := c.Params("key")
	userID := authmw.GetUserIDFromSession(c)
	if !taskkey.Valid(key) || h.keys == nil || userID == "" {
		return task.ErrTaskNotFound
	}
	hits, err := h.keys.FindTask(c.Context(), userID, key)
	if err != nil {
		return err
	}
	want := c.FormValue("tenant")
	for _, hit := range hits {
		if hit.TenantID == want {
			return h.switchAndOpen(c, userID, hit)
		}
	}
	return task.ErrTaskNotFound
}

// switchAndOpen makes the hit's tenant current (when it is not already) and
// redirects to the task. The id comes from storage, so the path is safe.
func (h *Handler) switchAndOpen(c fiber.Ctx, userID string, hit task.TenantTask) error {
	if hit.TenantID != tenantOf(c) {
		if err := authmw.SwitchTenant(c.Context(), session.FromContext(c), h.keys, userID, hit.TenantID); err != nil {
			return err
		}
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/tasks/" + hit.TaskID)
}

// openInCurrent is the single-tenant path: the key is looked up in the current
// tenant (and token areas) only.
func (h *Handler) openInCurrent(c fiber.Ctx, key string) error {
	t, err := h.svc.GetByKey(c.Context(), key)
	if err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/tasks/" + t.ID.Hex())
}

// tenantOf is the tenant the request works in.
func tenantOf(c fiber.Ctx) string { return tenant.Get(c.Context()) }
