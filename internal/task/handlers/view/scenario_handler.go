// Package view — scenario_handler.go serves the Scenarios panel of the task
// page (HERO-139): show, add, edit, remove; scenario_page_handler.go the
// Scenarios page (HERO-239). Every write goes through the
// task service's SetScenarios, which validates, logs the change and refuses
// the agent holding the claim.
package view

import (
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
)

// ScenarioHandler renders and edits the scenarios of a task.
type ScenarioHandler struct {
	tasks    task.Service
	editor   task.ScenarioEditor
	comments task.CommentService // the note of a reject that sends the task back
	names    task.Names          // the other people in a scenario's history; nil = "another member"
	log      *zap.Logger
}

// NewScenarioHandler creates the handler; editor is the same task service.
func NewScenarioHandler(tasks task.Service, editor task.ScenarioEditor, comments task.CommentService) *ScenarioHandler {
	return &ScenarioHandler{tasks: tasks, editor: editor, comments: comments, log: zap.NewNop()}
}

// WithNames names the other people of a shared space in a scenario's history.
func (h *ScenarioHandler) WithNames(n task.Names, log *zap.Logger) *ScenarioHandler {
	h.names, h.log = n, log
	return h
}

// RegisterRoutes registers the scenario routes on a protected group.
func (h *ScenarioHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/scenarios", h.show)
	r.Post("/tasks/:id/scenarios", h.add)
	r.Post("/tasks/:id/scenarios/:sid", h.edit)
	r.Delete("/tasks/:id/scenarios/:sid", h.remove)
	r.Post("/tasks/:id/scenarios/:sid/verdict", h.verdict)
	r.Post("/tasks/:id/prod-checks", h.runChecks)
	r.Get("/t/:key/scenarios", h.page) // the Scenarios page (HERO-239)
}

// runChecks queues the task's @prod checks. The worker refreshes the panel
// and report card through the task event stream.
func (h *ScenarioHandler) runChecks(c fiber.Ctx) error {
	pc, ok := h.editor.(task.ProdChecker)
	if !ok {
		return errx.Conflict("prod checks are not available")
	}
	_, err := pc.RunProdChecks(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return h.respond(c, t, "Checks queued. Results will appear here.")
}

// verdict records the owner's accept or reject (HERO-142). A reject with
// "back" moves a task in review back to in_progress and posts the note as a
// comment, so the agent sees why.
func (h *ScenarioHandler) verdict(c fiber.Ctx) error {
	id, sid, verdict, note := c.Params("id"), c.Params("sid"), c.FormValue("verdict"), strings.TrimSpace(c.FormValue("note"))
	// What the page showed. A form without it says nothing about what the owner saw.
	revs, ok := model.ParseScenarioRevs(c.FormValue("revs"))
	if !ok {
		return task.ErrVerdictOutdated
	}
	back := model.StatusInProgress
	wantBack := verdict == model.VerdictRejected && c.FormValue("back") == "1"
	if wantBack {
		// Check the move first: a workflow that forbids review → in_progress
		// must not leave a verdict and a comment behind a failed request.
		if cur, gerr := h.tasks.GetByID(c.Context(), id); gerr != nil {
			return gerr
		} else if cur.WorkStatus() == model.StatusReview {
			if err := h.editor.CanMoveTo(c.Context(), id, back); err != nil {
				return err
			}
		}
	}
	t, err := h.editor.SetVerdict(c.Context(), id, revs, sid, verdict, note)
	if err != nil {
		return err
	}
	if wantBack && t.WorkStatus() == model.StatusReview {
		body := "**" + sid + " rejected**"
		if note != "" {
			body += ": " + note
		}
		if _, cerr := h.comments.CreateTyped(c.Context(), id, body, model.CommentNote); cerr != nil {
			return cerr
		}
		if t, err = h.tasks.Update(c.Context(), id, &task.UpdateInput{Status: &back}); err != nil {
			return err
		}
		c.Set("HX-Refresh", "true") // the status, report and lists all change
	}
	return h.respond(c, t, "")
}

// show renders the panel; the task page loads it lazily like links.
func (h *ScenarioHandler) show(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return h.panel(c, t, "")
}

// panel renders the Scenarios block of the task page. It loads the task's
// subtasks (one query, tenant-scoped like every read) so the block can sum
// their scenarios (HERO-239); runResult is read to screen readers after a run.
func (h *ScenarioHandler) panel(c fiber.Ctx, t *model.Task, runResult string) error {
	subs, err := h.tasks.ListSubtasks(c.Context(), t.ID.Hex())
	if err != nil {
		return err
	}
	d := views.NewScenarioPanelData(t, subs)
	d.RunResult = runResult
	return renderTempl(c, views.ScenarioPanel(d))
}

func (h *ScenarioHandler) add(c fiber.Ctx) error {
	return h.change(c, func(items []task.ScenarioInput) ([]task.ScenarioInput, error) {
		return append(items, task.ScenarioInput{Text: c.FormValue("text")}), nil
	})
}

func (h *ScenarioHandler) edit(c fiber.Ctx) error {
	return h.change(c, func(items []task.ScenarioInput) ([]task.ScenarioInput, error) {
		for i := range items {
			if items[i].ID == c.Params("sid") {
				items[i].Text = c.FormValue("text")
				return items, nil
			}
		}
		return nil, errx.Validation("that scenario is gone; reload the page")
	})
}

func (h *ScenarioHandler) remove(c fiber.Ctx) error {
	return h.change(c, func(items []task.ScenarioInput) ([]task.ScenarioInput, error) {
		for i := range items {
			if items[i].ID == c.Params("sid") {
				return append(items[:i], items[i+1:]...), nil
			}
		}
		return nil, errx.Validation("that scenario is gone; reload the page")
	})
}

// change applies f to the task's current list and saves it. A refusal
// (422 invalid, 403 claim holder, 409 changed meanwhile) goes to app.js,
// which shows it at the top of the form.
func (h *ScenarioHandler) change(c fiber.Ctx, f func([]task.ScenarioInput) ([]task.ScenarioInput, error)) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	items := make([]task.ScenarioInput, 0, len(t.Scenarios)+1)
	for i := range t.Scenarios {
		items = append(items, task.ScenarioInput{ID: t.Scenarios[i].ID, Text: t.Scenarios[i].Text})
	}
	if items, err = f(items); err != nil {
		return err
	}
	updated, err := h.editor.SetScenarios(c.Context(), t.ID.Hex(), items)
	if err != nil {
		return err
	}
	return h.respond(c, updated, "")
}
