// Package web — panel.go is the GTD panel on the task page: dates, flag,
// repeat, tags, dependencies and reminders. Every form re-renders the panel.
package web

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/reminder"
	remindermodel "iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// DepView is a dependency as shown on the panel.
type DepView struct {
	ID, Key, Title string
	Done           bool
}

// Panel is the data of the GTD panel.
type Panel struct {
	TaskID, DeferDate, DueDate string
	Flagged                    bool
	Repeat                     *taskmodel.RepeatRule
	Tags                       []taskmodel.TagPair
	Deps                       []DepView
	Reminders                  []*remindermodel.Reminder
	RemindersOff               bool
	Error                      string
	// Overdue / DueToday colour the due date in the summary.
	Overdue, DueToday bool
}

func (h *Handler) registerPanelRoutes(r fiber.Router) {
	r.Get("/tasks/:id/gtd", h.panel)
	r.Post("/tasks/:id/gtd/schedule", h.panelSchedule)
	r.Get("/tasks/:id/gtd/summary", h.panelSummary)
	r.Post("/tasks/:id/gtd/repeat", h.panelRepeat)
	r.Post("/tasks/:id/gtd/tags", h.panelAddTag)
	r.Delete("/tasks/:id/gtd/tags/*", h.panelRemoveTag) // "*": nested keys contain "/"
	r.Post("/tasks/:id/gtd/deps", h.panelAddDep)
	r.Delete("/tasks/:id/gtd/deps/:depID", h.panelRemoveDep)
	r.Post("/tasks/:id/gtd/reminders", h.panelAddReminder)
	r.Delete("/tasks/:id/gtd/reminders/:rid", h.panelRemoveReminder)
}

// renderPanel loads the task and draws the edit panel; userErr is shown inline.
func (h *Handler) renderPanel(c fiber.Ctx, userErr string) error {
	p, err := h.loadPanel(c, userErr)
	if err != nil {
		return err
	}
	return render(c, PanelTemplate(p))
}

// panelSummary draws the compact read-only schedule (side sheet, Activity
// tab); its EDIT button loads the full panel in the same place.
func (h *Handler) panelSummary(c fiber.Ctx) error {
	p, err := h.loadPanel(c, "")
	if err != nil {
		return err
	}
	return render(c, PanelSummary(p))
}

// loadPanel gathers everything the panel and the summary show.
func (h *Handler) loadPanel(c fiber.Ctx, userErr string) (Panel, error) {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return Panel{}, err
	}
	p := Panel{TaskID: t.ID.Hex(), Flagged: t.Flagged, Tags: t.Tags, Error: userErr}
	if t.DeferUntil != nil {
		p.DeferDate = t.DeferUntil.Format("2006-01-02")
	}
	if t.DueAt != nil {
		p.DueDate = t.DueAt.Format("2006-01-02")
	}
	if t.Repeat != nil {
		rule := t.Repeat.Rule
		p.Repeat = &rule
	}
	for _, id := range t.DependsOn {
		if d, dErr := h.tasks.GetByID(c.Context(), id.Hex()); dErr == nil {
			p.Deps = append(p.Deps, DepView{ID: d.ID.Hex(), Key: d.Key, Title: d.Title, Done: d.Status == taskmodel.StatusDone})
		}
	}
	if h.reminders != nil {
		list, rErr := h.reminders.ListByTask(c.Context(), t.ID.Hex())
		if rErr != nil {
			return Panel{}, rErr
		}
		p.Reminders = list
	} else {
		p.RemindersOff = true
	}
	p.Overdue, p.DueToday = dueState(t.DueAt)
	return p, nil
}

// afterChange shows validation errors inside the panel instead of an error page.
func (h *Handler) afterChange(c fiber.Ctx, err error) error {
	var de *errx.Error
	if err != nil && errors.As(err, &de) && de.Kind() != errx.KindInternal && de.Kind() != errx.KindUnauthorized {
		return h.renderPanel(c, de.Error())
	}
	if err != nil {
		return err
	}
	changed(c)
	return h.renderPanel(c, "")
}

func (h *Handler) panel(c fiber.Ctx) error { return h.renderPanel(c, "") }

func (h *Handler) panelSchedule(c fiber.Ctx) error {
	deferUntil, due, flagged := c.FormValue("deferUntil"), c.FormValue("dueAt"), c.FormValue("flagged") == "on"
	_, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{DeferUntil: &deferUntil, DueAt: &due, Flagged: &flagged})
	if err != nil {
		return h.afterChange(c, err)
	}
	// Saved: close the editor and show the read-only schedule with the new
	// values at once. Re-rendering the editor looked like "nothing happened"
	// (HERO-246). A rejected value stays in the editor with its message.
	changed(c)
	return h.panelSummary(c)
}

func (h *Handler) panelRepeat(c fiber.Ctx) error {
	in := &task.UpdateInput{}
	if c.FormValue("every") == "" || c.FormValue("every") == "0" {
		in.ClearRepeat = true
	} else {
		every, convErr := strconv.Atoi(c.FormValue("every"))
		if convErr != nil {
			return h.renderPanel(c, "repeat every must be a number")
		}
		in.Repeat = &taskmodel.RepeatRule{Every: every, Unit: c.FormValue("unit"), From: c.FormValue("from")}
	}
	_, err := h.tasks.Update(c.Context(), c.Params("id"), in)
	return h.afterChange(c, err)
}

func (h *Handler) panelAddTag(c fiber.Ctx) error {
	key, value, _ := strings.Cut(c.FormValue("tag"), ":")
	_, err := h.tasks.SetTag(c.Context(), c.Params("id"), key, value)
	return h.afterChange(c, err)
}

// panelRemoveTag removes one value (?value=) or, without it, the whole key.
// The value travels in the query: it is free text and may contain "/".
func (h *Handler) panelRemoveTag(c fiber.Ctx) error {
	_, err := h.tasks.RemoveTag(c.Context(), c.Params("id"), tagRef(c.Params("*"), c.Query("value")))
	return h.afterChange(c, err)
}

// tagRef is the "key" or "key:value" form RemoveTag takes.
func tagRef(key, value string) string {
	if value == "" {
		return key
	}
	return key + ":" + value
}

// removeTagURL is the panel's delete URL for one chip (one key:value).
func removeTagURL(taskID string, t taskmodel.TagPair) string {
	u := "/tasks/" + taskID + "/gtd/tags/" + t.Key
	if t.Value != "" {
		u += "?value=" + url.QueryEscape(t.Value)
	}
	return u
}

// setDeps replaces the dependency list (keys resolved to IDs).
func (h *Handler) setDeps(c fiber.Ctx, ids []string) error {
	_, err := h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{DependsOn: ids})
	return h.afterChange(c, err)
}

func (h *Handler) currentDeps(c fiber.Ctx) ([]string, error) {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(t.DependsOn)+1)
	for _, d := range t.DependsOn {
		ids = append(ids, d.Hex())
	}
	return ids, nil
}

func (h *Handler) panelAddDep(c fiber.Ctx) error {
	dep, err := h.tasks.GetByKey(c.Context(), strings.ToUpper(strings.TrimSpace(c.FormValue("key"))))
	if err != nil {
		return h.renderPanel(c, "no task with key "+c.FormValue("key"))
	}
	ids, err := h.currentDeps(c)
	if err != nil {
		return err
	}
	return h.setDeps(c, append(ids, dep.ID.Hex()))
}

func (h *Handler) panelRemoveDep(c fiber.Ctx) error {
	ids, err := h.currentDeps(c)
	if err != nil {
		return err
	}
	keep := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != c.Params("depID") {
			keep = append(keep, id)
		}
	}
	return h.setDeps(c, keep)
}

func (h *Handler) panelAddReminder(c fiber.Ctx) error {
	if h.reminders == nil {
		return h.renderPanel(c, reminder.ErrSchedulerOff.Error())
	}
	_, err := h.reminders.Create(c.Context(), &reminder.CreateInput{
		TaskID: c.Params("id"), Cron: c.FormValue("cron"), Channel: c.FormValue("channel"),
		Target: c.FormValue("target"), Message: c.FormValue("message"),
	})
	return h.afterChange(c, err)
}

func (h *Handler) panelRemoveReminder(c fiber.Ctx) error {
	if h.reminders == nil {
		return h.renderPanel(c, reminder.ErrSchedulerOff.Error())
	}
	return h.afterChange(c, h.reminders.Delete(c.Context(), c.Params("rid")))
}
