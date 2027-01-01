package page

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// view builds the panel data of a task's pages.
func (h *Handler) view(c fiber.Ctx, taskID bson.ObjectID, taskKey string) (PanelView, error) {
	items, err := h.svc.List(c.Context(), taskID)
	if err != nil {
		return PanelView{}, err
	}
	v := PanelView{TaskID: taskID.Hex(), TaskKey: taskKey, Items: make([]PanelItem, 0, len(items))}
	v.Usage, v.UsageShort = h.usageLine(c.Context())
	for _, p := range items {
		v.Items = append(v.Items, PanelItem{
			ID: p.ID.Hex(), Title: p.Title, Author: authorOf(p), Size: sizeLabel(p.Size),
			PublicURL: PublicURL(h.originOf(p), p), Disabled: p.DisabledAt != nil,
			Version: p.Version, Versions: panelVersions(p),
		})
	}
	return v, nil
}

// usageLine is "12 of 500 MB used by files and pages" and its short phone
// form, or "" when no plan is wired or the lookup fails: the line is
// information, a failed read must not break the panel.
func (h *Handler) usageLine(ctx context.Context) (long, short string) {
	if h.usage == nil {
		return "", ""
	}
	u, err := h.usage.Usage(ctx)
	if err != nil || u == nil {
		return "", ""
	}
	return storageLine(u.StorageMB, u.Entitlements.MaxStorageMB), storageShort(u.StorageMB, u.Entitlements.MaxStorageMB)
}

func authorOf(p *Page) string { return nameOf(p.CreatedBy) }

func nameOf(a actor.Actor) string {
	if a.Name != "" {
		return a.Name
	}
	return "an agent"
}

func (h *Handler) renderPanel(c fiber.Ctx, taskID bson.ObjectID, taskKey string) error {
	v, err := h.view(c, taskID, taskKey)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Panel(v).Render(c.Context(), c)
}

func (h *Handler) panel(c fiber.Ctx) error {
	key, err := h.taskCheck(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	oid, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return ErrNotFound
	}
	return h.renderPanel(c, oid, key)
}

// answerLog returns the saved-answers list of the task's History tab.
func (h *Handler) answerLog(c fiber.Ctx) error {
	if _, err := h.taskCheck(c.Context(), c.Params("id")); err != nil {
		return err
	}
	oid, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return ErrNotFound
	}
	items, err := h.svc.AnswerLog(c.Context(), oid)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return AnswerLog(items).Render(c.Context(), c)
}

// authorize loads a page and checks the caller may see its task; key is the
// task's current key.
func (h *Handler) authorize(c fiber.Ctx) (p *Page, key string, err error) {
	p, err = h.svc.Get(c.Context(), c.Params("id"))
	if err != nil {
		return nil, "", err
	}
	if p.Kind != KindQuestions {
		return nil, "", ErrNotFound // a public page has no task to check against
	}
	if key, err = h.taskCheck(c.Context(), p.TaskID.Hex()); err != nil {
		return nil, "", err
	}
	return p, key, nil
}

// frame returns the sandboxed iframe of one page, loaded when its row opens.
func (h *Handler) frame(c fiber.Ctx) error {
	p, key, err := h.authorize(c)
	if err != nil {
		return err
	}
	src := httpsURL(FrameURL(h.originOf(p), p))
	if src == "" {
		return ErrNotFound
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Frame(src, p.Title, p.ID.Hex(), key, p.Version).Render(c.Context(), c)
}

// remove unpublishes a page and re-renders the panel.
func (h *Handler) remove(c fiber.Ctx) error {
	p, key, err := h.authorize(c)
	if err != nil {
		return err
	}
	if _, err := h.svc.Delete(c.Context(), p.ID.Hex()); err != nil {
		return err
	}
	return h.renderPanel(c, p.TaskID, key)
}

// full serves the full-size view of one page on the hub. It exists because
// the page's own address on the pages host is read-only (it is the address
// that may be shared), and the owner who opens a long page "big" from the
// task must still have every answer saved. The view uses the hub layout, so
// static/js/pages.js saves answers here exactly as in the panel's frame.
func (h *Handler) full(c fiber.Ctx) error {
	p, err := h.pageOfTask(c)
	if err != nil {
		return err
	}
	if p.Kind != KindQuestions {
		return ErrNotFound
	}
	// The canonical key, not the URL segment: the answers URLs pages.js builds
	// from it must match the task even when it was opened by an old key.
	key, err := h.taskCheck(c.Context(), p.TaskID.Hex())
	if err != nil {
		return err
	}
	if v := c.Query("v"); v != "" {
		if p, err = p.atQuery(v); err != nil {
			return err
		}
		p = p.pinned() // a version asked for by its number is only read
	}
	src := httpsURL(FrameURL(h.originOf(p), p))
	if src == "" {
		return ErrNotFound
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Full(FullView{Title: p.Title, TaskKey: key, PageID: p.ID.Hex(), Src: src, Version: p.Version, Old: oldNote(p, fullPath(key, p.ID.Hex()))}).Render(c.Context(), c)
}
