// Package view — parent_handler.go serves the "parent" row of the task page:
// the display, the picker, the search behind it and the move itself. The
// move goes through the move service, so the guards and the history line are
// the same as for MCP update_task.
package view

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// maxParentChoices bounds the picker list; typing narrows it down.
const maxParentChoices = 12

// ParentMover puts a task under another parent ("" = top level).
type ParentMover interface {
	SetParent(ctx context.Context, taskID, newParentID string) (*taskmodel.Task, error)
}

// ParentHandler renders and changes a task's parent.
type ParentHandler struct {
	tasks task.Service
	mover ParentMover
}

// NewParentHandler creates the handler.
func NewParentHandler(tasks task.Service, mover ParentMover) *ParentHandler {
	return &ParentHandler{tasks: tasks, mover: mover}
}

// RegisterRoutes registers the routes on a protected group.
func (h *ParentHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/parent", h.display)
	r.Get("/tasks/:id/parent/edit", h.edit)
	r.Get("/tasks/:id/parent/search", h.search)
	r.Post("/tasks/:id/parent", h.move)
}

// withParent fills the parent's key and title of item from the task service.
// A parent that cannot be read leaves the row as "top level" rather than
// breaking the page: the task itself is what the page is about.
func withParent(ctx context.Context, tasks task.Service, t *taskmodel.Task) views.TaskItem {
	item := views.FromModel(t)
	if t.ParentTaskID == nil {
		return item
	}
	if p, err := tasks.GetByID(ctx, t.ParentTaskID.Hex()); err == nil {
		item.ParentKey, item.ParentTitle = p.Key, p.Title
	}
	return item
}

func (h *ParentHandler) display(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskParentDisplay(withParent(c.Context(), h.tasks, t), true))
}

func (h *ParentHandler) edit(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.TaskParentEdit(views.FromModel(t)))
}

// search lists tasks of the same project whose key or title contains q.
// The task itself, its descendants (a cycle) and its current parent are left
// out; the service still checks every move, this only keeps the list useful.
func (h *ParentHandler) search(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	all, err := h.tasks.List(c.Context(), t.ProjectID.Hex())
	if err != nil {
		return err
	}
	q := c.Query("q")
	choices, total := parentChoices(t, all, q)
	// "Top level" is offered before a search only: with a query it would sit
	// under every unrelated result.
	return renderTempl(c, views.ParentResults(t.ID.Hex(), choices, total, t.ParentTaskID != nil && strings.TrimSpace(q) == ""))
}

// parentChoices filters the project's tasks for the picker, most recently
// changed first, and returns at most maxParentChoices of them plus how many
// matched in all.
func parentChoices(t *taskmodel.Task, all []*taskmodel.Task, q string) (choices []views.ParentChoice, total int) {
	q = strings.ToLower(strings.TrimSpace(q))
	banned := branchIDs(t.ID, all)
	var picked []*taskmodel.Task
	for _, cand := range all {
		if banned[cand.ID] || (t.ParentTaskID != nil && cand.ID == *t.ParentTaskID) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(cand.Key), q) && !strings.Contains(strings.ToLower(cand.Title), q) {
			continue
		}
		picked = append(picked, cand)
	}
	sort.Slice(picked, func(i, j int) bool { return picked[i].UpdatedAt.After(picked[j].UpdatedAt) })
	total = len(picked)
	if len(picked) > maxParentChoices {
		picked = picked[:maxParentChoices]
	}
	out := make([]views.ParentChoice, 0, len(picked))
	for _, p := range picked {
		out = append(out, views.ParentChoice{ID: p.ID.Hex(), Key: p.Key, Title: p.Title, Status: p.Status})
	}
	return out, total
}

// branchIDs is the set holding root and all its descendants within all.
func branchIDs(root bson.ObjectID, all []*taskmodel.Task) map[bson.ObjectID]bool {
	children := map[bson.ObjectID][]bson.ObjectID{}
	for _, t := range all {
		if t.ParentTaskID != nil {
			children[*t.ParentTaskID] = append(children[*t.ParentTaskID], t.ID)
		}
	}
	set := map[bson.ObjectID]bool{root: true}
	for queue := []bson.ObjectID{root}; len(queue) > 0; {
		id := queue[0]
		queue = queue[1:]
		for _, ch := range children[id] {
			if !set[ch] {
				set[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	return set
}

// move applies the choice. An empty parent_id detaches. A refusal (cycle,
// other project, too deep) is a 422 whose message app.js shows on the form;
// success redirects to the page so every part shows the new place.
func (h *ParentHandler) move(c fiber.Ctx) error {
	if _, err := h.mover.SetParent(c.Context(), c.Params("id"), c.FormValue("parent_id")); err != nil {
		return err
	}
	c.Set("HX-Redirect", fmt.Sprintf("/tasks/%s", c.Params("id")))
	return c.SendStatus(fiber.StatusOK)
}
