// Package web — panel.go is the GTD panel on the task page: dates, flag,
// repeat, tags, dependencies and reminders. Every form re-renders the panel.
package web

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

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
	TaskID, DeferDate, DeferReason, DueDate string
	Flagged                                 bool
	Repeat                                  *taskmodel.RepeatRule
	Deps                                    []DepView
	Reminders                               []*remindermodel.Reminder
	RemindersOff                            bool
	Error                                   string
	// Overdue / DueToday colour the due date in the summary.
	Overdue, DueToday bool
}

func (h *Handler) registerPanelRoutes(r fiber.Router) {
	r.Get("/tasks/:id/gtd", h.panel)
	r.Post("/tasks/:id/gtd/schedule", h.panelSchedule)
	r.Get("/tasks/:id/gtd/summary", h.panelSummary)
	r.Post("/tasks/:id/gtd/repeat", h.panelRepeat)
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
	p := Panel{TaskID: t.ID.Hex(), Flagged: t.Flagged, Error: userErr}
	if t.DeferUntil != nil {
		p.DeferDate, p.DeferReason = t.DeferUntil.Format("2006-01-02"), t.DeferReason
	}
	if t.DueAt != nil {
		p.DueDate = t.DueAt.Format("2006-01-02")
	}
	if t.Repeat != nil {
		rule := t.Repeat.Rule
		p.Repeat = &rule
	}
	p.Deps = h.readDependencies(c.Context(), t.DependsOn)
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

// changedDay is the typed day, or nil (keep) when it is the stored one: the
// field has no time, so writing it back would move 15:30 to midnight.
func changedDay(typed string, stored *time.Time) *string {
	if stored != nil && typed == stored.Format(time.DateOnly) {
		return nil
	}
	return &typed
}

// scheduleRefused draws the editor with the message and with what was typed,
// so that a refused date or reason does not have to be typed again.
func (h *Handler) scheduleRefused(c fiber.Ctx, err error) error {
	var de *errx.Error
	if !errors.As(err, &de) || de.Kind() != errx.KindValidation {
		return h.afterChange(c, err)
	}
	if de.Field() != "" {
		return err // app.js shows it at the field; the form stays as typed
	}
	p, lErr := h.loadPanel(c, de.Error())
	if lErr != nil {
		return lErr
	}
	p.DeferDate, p.DeferReason = c.FormValue("deferUntil"), c.FormValue("deferReason")
	p.DueDate, p.Flagged = c.FormValue("dueAt"), c.FormValue("flagged") == "on"
	return render(c, PanelTemplate(p))
}

func (h *Handler) panel(c fiber.Ctx) error { return h.renderPanel(c, "") }

func (h *Handler) panelSchedule(c fiber.Ctx) error {
	deferUntil, reason := c.FormValue("deferUntil"), c.FormValue("deferReason")
	due, flagged := c.FormValue("dueAt"), c.FormValue("flagged") == "on"
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	_, err = h.tasks.Update(c.Context(), c.Params("id"), &task.UpdateInput{
		DeferUntil: changedDay(deferUntil, t.DeferUntil), DeferReason: &reason, DueAt: changedDay(due, t.DueAt), Flagged: &flagged,
	})
	if err != nil {
		return h.scheduleRefused(c, err)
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

// tagRef is the "key" or "key:value" form RemoveTag takes.
func tagRef(key, value string) string {
	if value == "" {
		return key
	}
	return key + ":" + value
}

// setDeps replaces the dependency list with what edit makes of the stored one,
// made again when an agent changed the task meanwhile.
func (h *Handler) setDeps(c fiber.Ctx, edit func(ids []string) []string) error {
	_, err := task.UpdateCompared(c.Context(), h.tasks, c.Params("id"), func(t *taskmodel.Task) (*task.UpdateInput, error) {
		ids := make([]string, 0, len(t.DependsOn)+1)
		for _, d := range t.DependsOn {
			ids = append(ids, d.Hex())
		}
		return &task.UpdateInput{DependsOn: edit(ids)}, nil
	})
	return h.afterChange(c, err)
}

func (h *Handler) panelAddDep(c fiber.Ctx) error {
	dep, err := h.tasks.GetByKey(c.Context(), strings.ToUpper(strings.TrimSpace(c.FormValue("key"))))
	if err != nil {
		return h.renderPanel(c, "no task with key "+c.FormValue("key"))
	}
	return h.setDeps(c, func(ids []string) []string { return append(ids, dep.ID.Hex()) })
}

func (h *Handler) panelRemoveDep(c fiber.Ctx) error {
	return h.setDeps(c, func(ids []string) []string {
		return slices.DeleteFunc(ids, func(id string) bool { return id == c.Params("depID") })
	})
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

// scheduleTriggers also wakes the summary when a displayed dependency is renamed or completed.
func scheduleTriggers(p *Panel) string {
	triggers := "task-panel-schedule-" + p.TaskID + " from:body, task-panel-reminders-" + p.TaskID + " from:body, task-changed from:body, poll-offline-5m from:body"
	for _, dep := range p.Deps {
		triggers += ", task-panel-dependency-" + dep.ID + " from:body"
	}
	return triggers
}
