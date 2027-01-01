// Package handlers serves the orchestrator card of the project page and its
// settings page.
package handlers

import (
	"context"
	"errors"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/orchestrator/views"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Orchestrator is what the pages need of the service.
type Orchestrator interface {
	State(ctx context.Context, projectID bson.ObjectID) (*orchestrator.State, error)
	// Form is the state and the sessions of the settings page, of one copy of the settings.
	Form(ctx context.Context, projectID bson.ObjectID) (*orchestrator.State, []orchestrator.Session, error)
	Save(ctx context.Context, projectID bson.ObjectID, in *service.Input) error
	SetPaused(ctx context.Context, projectID bson.ObjectID, paused bool) error
	StopOwn(ctx context.Context, projectID bson.ObjectID) error
	// Log returns a page of its own runs that come after the cursor.
	Log(ctx context.Context, projectID bson.ObjectID, before orchestrator.RunCursor) (page []orchestrator.LoggedRun, older bool, err error)
}

// Projects loads a project of the person; one they cannot see is not found.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Work lists the tasks somebody has: handed out, claimed, under review.
type Work interface {
	Held(ctx context.Context, projectID string) ([]*taskmodel.Task, error)
}

// Names tells which sessions hold tasks.
type Names interface {
	// SessionsHolding returns the person's sessions with these ids and those
	// that may hold what is held under these actor ids, the likeliest first.
	SessionsHolding(ctx context.Context, ids, actorIDs []string) ([]eventmodel.Session, error)
}

// Handler serves the pages.
type Handler struct {
	svc      Orchestrator
	projects Projects
	work     Work
	names    Names
}

// New creates the handler.
func New(svc Orchestrator, projects Projects, work Work, names Names) *Handler {
	return &Handler{svc: svc, projects: projects, work: work, names: names}
}

// RegisterRoutes mounts the pages on the session group: an API token cannot
// reach these paths.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/orchestrator", h.card)
	r.Post("/projects/:id/orchestrator/pause", h.pause)
	r.Post("/projects/:id/orchestrator/resume", h.resume)
	r.Post("/projects/:id/orchestrator/stop", h.stop)
	r.Get("/projects/:id/settings/orchestrator", h.page)
	r.Post("/projects/:id/settings/orchestrator", h.save)
}

func (h *Handler) project(c fiber.Ctx) (*projectmodel.Project, error) {
	if _, err := bson.ObjectIDFromHex(c.Params("id")); err != nil {
		return nil, errx.NotFound("project not found")
	}
	return h.projects.GetByID(c.Context(), c.Params("id"))
}

func render(c fiber.Ctx, t templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return t.Render(c.Context(), c)
}

func (h *Handler) card(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	return h.renderCard(c, p, "")
}

func (h *Handler) renderCard(c fiber.Ctx, p *projectmodel.Project, said string) error {
	v := &views.CardView{ProjectID: p.ID.Hex(), ProjectKey: p.Key, Said: said}
	// The cursor stands in the page's own address: a wrong one is the newest page.
	if before, ok := orchestrator.ParseRunCursor(c.Query(views.LogCursor)); ok {
		v.Before = before
	}
	g, ctx := errgroup.WithContext(c.Context())
	g.Go(func() (err error) {
		if v.State, err = h.svc.State(ctx, p.ID); err != nil || !v.Settings.On {
			return err
		}
		held, err := h.work.Held(ctx, v.ProjectID)
		if err != nil {
			return err
		}
		ids, actors := views.HolderIDs(held)
		sessions, err := h.names.SessionsHolding(ctx, ids, actors)
		v.Work = views.NewWork(held, sessions, utc.Now())
		return err
	})
	g.Go(func() (err error) {
		v.Log, v.Older, err = h.svc.Log(ctx, p.ID, v.Before)
		return err
	})
	if err := g.Wait(); err != nil {
		return err
	}
	return render(c, views.Card(v))
}

func (h *Handler) pause(c fiber.Ctx) error {
	return h.setPaused(c, true, "The orchestrator is paused: no run starts.")
}

func (h *Handler) resume(c fiber.Ctx) error {
	return h.setPaused(c, false, "The orchestrator goes on.")
}

func (h *Handler) setPaused(c fiber.Ctx, paused bool, said string) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	if err = h.svc.SetPaused(project.WithOwnerSession(c.Context()), p.ID, paused); err != nil {
		return err
	}
	return h.renderCard(c, p, said)
}

func (h *Handler) stop(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	err = h.svc.StopOwn(project.WithOwnerSession(c.Context()), p.ID)
	var de *errx.Error
	if errors.As(err, &de) && de.Kind() == errx.KindConflict { // it ended or changed meanwhile: show the card as it is now
		return h.renderCard(c, p, de.Error())
	}
	if err != nil {
		return err
	}
	return h.renderCard(c, p, "Stop is sent. The card says how the run is doing.")
}

func (h *Handler) form(c fiber.Ctx, p *projectmodel.Project) (*views.SettingsView, error) {
	st, open, err := h.svc.Form(c.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	return views.NewSettingsView(p, st, open), nil
}

func (h *Handler) page(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	v, err := h.form(c, p)
	if err != nil {
		return err
	}
	return render(c, views.SettingsPage(v))
}

// save answers with the saved form; a refusal is a 422 the page shows at the
// field it is about, and what was typed stays.
func (h *Handler) save(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	in, err := read(c)
	if err != nil {
		return err
	}
	if err = h.svc.Save(project.WithOwnerSession(c.Context()), p.ID, in); err != nil {
		return err
	}
	v, err := h.form(c, p)
	if err != nil {
		return errx.Conflict("the settings are saved, but could not be shown: load the page again").Wrap(err)
	}
	v.Saved = true
	return render(c, views.SettingsForm(v))
}
