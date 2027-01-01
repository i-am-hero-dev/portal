package page

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/pkg/errx"
)

// registerPublicManage mounts the owner's list of public pages. Everything
// is under /settings/pages, which area-limited sessions and the demo account
// are kept out of (a public page is not in any area).
func (h *Handler) registerPublicManage(r fiber.Router) {
	r.Get("/settings/pages", h.publicList)
	r.Delete("/settings/pages/:id", h.publicRemove)
	r.Post("/settings/pages/copy/:id", h.publicCopy)
	r.Get("/settings/pages/copy/:id/status/:job", h.copyStatus)
}

// publicView lists the public pages. fresh is the id of the page to mark NEW;
// it is only compared with the ids of the list, never printed.
func (h *Handler) publicView(c fiber.Ctx, fresh string) (PublicView, error) {
	items, err := h.svc.ListPublic(c.Context())
	if err != nil {
		return PublicView{}, err
	}
	v := PublicView{Items: make([]PublicItem, 0, len(items))}
	if job, e := bson.ObjectIDFromHex(c.Query("copy")); e == nil {
		if source, e := bson.ObjectIDFromHex(c.Query("source")); e == nil {
			v.CopyJob, v.CopySource = job.Hex(), source.Hex()
		}
	}
	for _, p := range items {
		v.Items = append(v.Items, PublicItem{
			ID: p.ID.Hex(), Title: p.Title, Size: sizeLabel(p.Size),
			When: p.CreatedAt.UTC().Format("2006-01-02"), PublicURL: PublicURL(h.originOf(p), p),
			New: fresh != "" && fresh == p.ID.Hex(), Disabled: p.DisabledAt != nil,
		})
	}
	return v, nil
}

// publicList renders the full page, or just the list for an htmx swap.
func (h *Handler) publicList(c fiber.Ctx) error {
	v, err := h.publicView(c, c.Query("new"))
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	if c.Get("HX-Request") == "true" {
		return PublicList(v).Render(c.Context(), c)
	}
	return PublicPage(v).Render(c.Context(), c)
}

// publicRemove unpublishes a public page and re-renders the list. A page that
// is already gone (another tab, a second click) is not an error: the fresh
// list is the answer, and the dead row disappears. A task page is "not found"
// here too, so this route cannot remove one.
func (h *Handler) publicRemove(c fiber.Ctx) error {
	p, err := h.svc.GetPublic(c.Context(), c.Params("id"))
	if errors.Is(err, ErrNotFound) {
		return h.publicList(c)
	}
	if err != nil {
		return err
	}
	if _, err := h.svc.Delete(c.Context(), p.ID.Hex()); err != nil {
		return err
	}
	return h.publicList(c)
}

// publicCopy publishes a public copy of a task page and sends the browser to
// the list, where the new address can be copied. The caller must be able to
// see the page's task (same check as opening the page).
func (h *Handler) publicCopy(c fiber.Ctx) error {
	p, _, err := h.authorize(c)
	if err != nil {
		return err
	}
	if h.svc.copyJobs != nil {
		return h.queueCopy(c, p)
	}
	if h.svc.deleteObject != nil {
		return errx.Conflict("background page copies are unavailable")
	}
	cp, err := h.svc.PublishCopy(c.Context(), p)
	if err != nil {
		return err
	}
	// The new copy's id marks its row on the list; it is hex, so safe in a URL.
	c.Set("HX-Redirect", "/settings/pages?new="+cp.ID.Hex())
	return c.SendStatus(fiber.StatusNoContent)
}
