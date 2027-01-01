// Package view — link_handler.go serves the Links panel of the task page:
// show, add one link, remove one link. Both writes go through task.Service
// Update, which validates the whole list (schemes, limits) and publishes
// task.updated like any other change.
package view

import (
	"context"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// RepoFiles has the stored copies of linked repo files.
type RepoFiles interface {
	// OfTask returns the answers for the linked files of t by model.RepoFile.Key.
	OfTask(ctx context.Context, t *model.Task) (map[string]*repofile.File, error)
}

// LinkHandler renders and edits the links of a task.
type LinkHandler struct {
	taskSvc task.Service
	log     *zap.Logger
	// shared counts tasks per link key for the "≡ N tasks" action; nil
	// leaves the action out.
	shared task.LinkQueries
	// files has the stored copies of linked repo files; nil where nothing
	// reads them (no GitHub App), and then such a link is only a link.
	files RepoFiles
}

// NewLinkHandler creates the link panel handler.
func NewLinkHandler(taskSvc task.Service, log *zap.Logger) *LinkHandler {
	return &LinkHandler{taskSvc: taskSvc, log: log}
}

// WithLinkQueries enables the "tasks sharing this link" action.
func (h *LinkHandler) WithLinkQueries(q task.LinkQueries) *LinkHandler {
	h.shared = q
	return h
}

// WithFiles shows the linked repo files in the panel. Do not call it with a nil
// *repofile.Service: as an interface that is not nil.
func (h *LinkHandler) WithFiles(files RepoFiles) *LinkHandler {
	h.files = files
	return h
}

// panel builds the panel data of a task. The shared counts are decoration
// (one aggregate for all rows): a failure is logged and the panel renders
// without the action.
func (h *LinkHandler) panel(c fiber.Ctx, t *model.Task) views.LinkPanelData {
	d := views.NewLinkPanelData(t, actor.OwnerOr(c.Context(), t.TenantID))
	if h.files != nil {
		if files, err := h.files.OfTask(c.Context(), t); err != nil {
			logctx.L(c.Context(), h.log).Warn("linked repo files", zap.String("task", t.ID.Hex()), zap.Error(err))
		} else {
			d = d.WithFiles(files)
		}
	}
	if h.shared == nil || len(t.Links) == 0 {
		return d
	}
	counts, err := h.shared.CountByLinks(c.Context(), d.LinkKeys())
	if err != nil {
		logctx.L(c.Context(), h.log).Warn("count tasks sharing links", zap.String("task", t.ID.Hex()), zap.Error(err))
		return d
	}
	return d.WithShared(counts)
}

// RegisterRoutes registers the link routes on a protected group.
func (h *LinkHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/links", h.show)
	r.Get("/tasks/:id/checks", h.checks)
	r.Post("/tasks/:id/links", h.add)
	r.Delete("/tasks/:id/links/:index", h.remove)
	r.Post("/tasks/:id/links/:index/confirm", h.confirm)
}

// show renders the panel; the task page loads it lazily like attachments.
func (h *LinkHandler) show(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.LinkPanel(h.panel(c, t)))
}

// add appends the submitted link. An invalid URL comes back as a 422 whose
// message app.js shows at the top of the form.
func (h *LinkHandler) add(c fiber.Ctx) error {
	added := model.Link{Kind: c.FormValue("kind"), Title: c.FormValue("title"), URL: c.FormValue("url"), Note: c.FormValue("note")}
	return h.save(c, func(t *model.Task) ([]model.Link, error) {
		if t.HasOthersVaultLink(added.URL, actor.OwnerOr(c.Context(), t.TenantID)) {
			return nil, model.ErrOthersVaultLink
		}
		// Checked alone first: an error in the whole list names the link by its
		// number, and the person typed only this one.
		alone, err := model.NormalizeLinks([]model.Link{added})
		if err != nil {
			return nil, err
		}
		if err := model.SettleFileLinks(t.Links, alone); err != nil {
			return nil, err
		}
		return append(append([]model.Link{}, t.Links...), added), nil
	})
}

// remove drops the link at :index. The "url" value must match the stored
// link, so a stale page cannot delete a different row after the list changed.
func (h *LinkHandler) remove(c fiber.Ctx) error {
	return h.save(c, func(t *model.Task) ([]model.Link, error) {
		i, convErr := strconv.Atoi(c.Params("index"))
		if convErr != nil || i < 0 || i >= len(t.Links) || t.Links[i].URL != c.FormValue("url") {
			return nil, errx.Validation("the link list changed; reload the page and try again")
		}
		return append(append([]model.Link{}, t.Links[:i]...), t.Links[i+1:]...), nil
	})
}

// save replaces the list with what edit makes of the stored one, made again
// when an agent changed the task meanwhile, and re-renders the panel from the
// stored result.
func (h *LinkHandler) save(c fiber.Ctx, edit func(*model.Task) ([]model.Link, error)) error {
	updated, err := task.UpdateCompared(c.Context(), h.taskSvc, c.Params("id"), func(t *model.Task) (*task.UpdateInput, error) {
		links, err := edit(t)
		if err != nil {
			return nil, err
		}
		return &task.UpdateInput{Links: &links}, nil
	})
	if err != nil {
		return err
	}
	return renderTempl(c, views.LinkPanel(h.panel(c, updated)))
}

// confirm lets agents open a vault link an agent added (HERO-274). Like
// remove, the "url" value must match the row, so a stale page cannot confirm
// a different link; the service refuses anyone but a person.
func (h *LinkHandler) confirm(c fiber.Ctx) error {
	lc, ok := h.taskSvc.(task.LinkConfirmer)
	if !ok {
		return errx.NotFound("confirming links is not available")
	}
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	i, convErr := strconv.Atoi(c.Params("index"))
	if convErr != nil || i < 0 || i >= len(t.Links) || t.Links[i].URL != c.FormValue("url") {
		return errx.Validation("the link list changed; reload the page and try again")
	}
	updated, err := lc.ConfirmLink(c.Context(), t.ID.Hex(), t.Links[i].URL)
	if err != nil {
		return err
	}
	return renderTempl(c, views.LinkPanel(h.panel(c, updated)))
}
