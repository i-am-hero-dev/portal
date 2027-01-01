// Package handlers serves the task tier screens: the block on the project
// page, the project's set editor and Settings → Tiers.
package handlers

import (
	"context"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Sets is what the handlers need of the tier service.
type Sets interface {
	Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error)
	UserSet(ctx context.Context) (tasktier.Set, error)
	SaveUser(ctx context.Context, text string) ([]tasktier.Issue, error)
	ResetUser(ctx context.Context) error
	SaveProject(ctx context.Context, projectID bson.ObjectID, text string) ([]tasktier.Issue, error)
	CopyUserToProject(ctx context.Context, projectID bson.ObjectID) error
	ClearProject(ctx context.Context, projectID bson.ObjectID) error
	SetGates(ctx context.Context, projectID bson.ObjectID, on bool) error
}

// Projects looks a project up by id; the project service answers it and its
// tenant check is what keeps one tenant out of another's project.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Handler serves the tier pages.
type Handler struct {
	sets     Sets
	projects Projects
	tasks    Tasks       // nil = no task Tier block (WithTasks)
	values   Values      // idem
	calib    Calibrator  // nil = no calibration page (WithCalibration)
	predict  Predictions // nil = no prediction line or button (WithPredictions)
	log      *zap.Logger
}

// New creates the handler. The hub wires all three dependencies statically,
// so there is nothing to validate at runtime.
func New(sets Sets, projects Projects, log *zap.Logger) *Handler {
	return &Handler{sets: sets, projects: projects, log: log}
}

// RegisterRoutes mounts the pages on the session group (settings paths are
// outside the API token paths, so a token cannot edit the sets).
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/tiers/block", h.block)
	r.Get("/projects/:id/tiers", h.projectPage)
	r.Post("/projects/:id/tiers", h.projectSave)
	r.Post("/projects/:id/tiers/check", h.projectCheck)
	r.Post("/projects/:id/tiers/copy", h.projectCopy)
	r.Post("/projects/:id/tiers/clear", h.projectClear)
	r.Post("/projects/:id/tiers/gates/on", h.gates(true))
	r.Post("/projects/:id/tiers/gates/off", h.gates(false))
	r.Get("/settings/tiers", h.userPage)
	r.Post("/settings/tiers", h.userSave)
	r.Post("/settings/tiers/check", h.userCheck)
	r.Post("/settings/tiers/reset", h.userReset)
	if h.calib != nil {
		r.Get("/projects/:id/tiers/calibration", h.calibration)
		r.Get("/projects/:id/tiers/calibration/tasks", h.calibrationTasks)
	}
	h.registerTaskRoutes(r)
}

func render(c fiber.Ctx, comp templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return comp.Render(c.Context(), c)
}

// project loads the project of the :id param; a malformed id is a 404.
func (h *Handler) project(c fiber.Ctx) (*projectmodel.Project, error) {
	if _, err := bson.ObjectIDFromHex(c.Params("id")); err != nil {
		return nil, errx.NotFound("project not found")
	}
	return h.projects.GetByID(c.Context(), c.Params("id"))
}

// block renders the project page block. A failure to resolve is shown inside
// the block, not as an error page: the block is loaded by htmx into a page
// that is already open.
func (h *Handler) block(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	return h.renderBlock(c, p)
}

// gates turns the project's tier gates switch on or off and answers with the
// block, which shows the new state. Session routes only: an API token cannot
// reach this path, so an agent cannot switch the gates that hold it.
func (h *Handler) gates(on bool) fiber.Handler {
	return func(c fiber.Ctx) error {
		p, err := h.project(c)
		if err != nil {
			return err
		}
		if err = h.sets.SetGates(c.Context(), p.ID, on); err != nil {
			return err
		}
		logctx.L(c.Context(), h.log).Info("task tier gates switched", zap.String("project", p.Key), zap.Bool("on", on))
		return h.renderBlock(c, p)
	}
}

func (h *Handler) renderBlock(c fiber.Ctx, p *projectmodel.Project) error {
	a, err := h.sets.Active(c.Context(), p.ID)
	if err != nil {
		logctx.L(c.Context(), h.log).Error("resolve task tier set", zap.String("project", p.Key), zap.Error(err))
		return render(c, views.Block(views.BlockView{ProjectID: p.ID.Hex(), Err: "The tier set could not be read now. Reload the page to try again."}))
	}
	return render(c, views.Block(views.BlockView{ProjectID: p.ID.Hex(), Active: &a}))
}
