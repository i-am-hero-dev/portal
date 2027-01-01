package page

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func (h *Handler) queueCopy(c fiber.Ctx, p *Page) error {
	tid := tenant.MustGet(c.Context())
	in := CopyInput{TenantID: tid, Actor: actor.FromContext(c.Context(), tid), OwnerID: actor.OwnerOr(c.Context(), tid), Source: p.ID, Target: bson.NewObjectID(), Version: p.Version}
	if p.Kind != KindQuestions {
		return ErrNotFound
	}
	if err := h.svc.admit(c.Context(), tid); err != nil {
		return err
	}
	if err := h.svc.copyJobs.Start(c.Context(), in); err != nil {
		return err
	}
	c.Set("HX-Redirect", "/settings/pages?copy="+in.Target.Hex()+"&source="+in.Source.Hex())
	return c.SendStatus(fiber.StatusNoContent)
}

// copyStatus answers the page that waits for a copy: nothing while it runs,
// the list with the new page when it is made, else why it was not.
func (h *Handler) copyStatus(c fiber.Ctx) error {
	if h.svc.copyJobs == nil {
		return errx.Conflict("background page copies are unavailable")
	}
	id, err := bson.ObjectIDFromHex(c.Params("job"))
	if err != nil {
		return ErrNotFound
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	// The copy itself is the best proof, also when its source is gone by now.
	if _, err = h.svc.GetPublic(c.Context(), id.Hex()); err == nil {
		return h.copyMade(c, id)
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	p, _, err := h.authorize(c)
	if errors.Is(err, ErrNotFound) {
		return copyNotMade(c, "the page no longer exists")
	}
	if err != nil {
		return err
	}
	state, err := h.svc.copyJobs.Status(c.Context(), CopyInput{
		TenantID: tenant.MustGet(c.Context()), Source: p.ID, Target: id,
	})
	switch {
	case err != nil:
		return err
	case !state.Done:
		return c.SendStatus(fiber.StatusNoContent)
	case state.Reason != "":
		return copyNotMade(c, state.Reason)
	}
	return h.copyMade(c, id)
}

// copyMade swaps the new list in and replaces the address, so Back leads to
// the task and not to the waiting line again.
func (h *Handler) copyMade(c fiber.Ctx, id bson.ObjectID) error {
	v, err := h.publicView(c, id.Hex())
	if err != nil {
		return err
	}
	v.Swap = true
	c.Set("HX-Replace-Url", "/settings/pages?new="+id.Hex())
	c.Set("Content-Type", "text/html; charset=utf-8")
	return publicCopyMade(v).Render(c.Context(), c)
}

func copyNotMade(c fiber.Ctx, reason string) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return publicCopyFailed(reason).Render(c.Context(), c)
}
