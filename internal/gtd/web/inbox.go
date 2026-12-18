// Package web — inbox.go serves the inbox page: capture, process, discard.
package web

import (
	"errors"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/inbox"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/errx"
)

// InboxItem is one inbox entry for display.
type InboxItem struct {
	ID, Content, Source, Age string
	// Hint and Reason are the triage's suggestion (HERO-315); "" = none.
	Hint, Reason string
	triage       *thoughtmodel.Triage
}

// ProcessForm is the inline "turn into a task" form.
type ProcessForm struct {
	Item     InboxItem
	Title    string
	Projects []Option
	Error    string
	// Tags, DuplicateOf, Reason and Someday come from the triage (HERO-315).
	Tags, DuplicateOf, Reason string
	Someday                   bool
}

func itemFor(t *thoughtmodel.Thought) InboxItem {
	it := InboxItem{ID: t.ID.Hex(), Content: t.Content, Source: string(t.Source), Age: t.CreatedAt.Format("Jan 2 15:04"), triage: t.Triage}
	if it.Hint = triageHint(t.Triage); it.Hint != "" {
		it.Reason = t.Triage.Reason
	}
	return it
}

func (h *Handler) inboxPage(c fiber.Ctx) error {
	items, err := h.inbox.List(c.Context())
	if err != nil {
		return err
	}
	// A suggested project that was since dropped or renamed is not shown:
	// the form could not select it (HERO-315 UI review).
	var known map[string]bool // nil when the list failed: show as stored
	if projects, perr := h.projects.List(c.Context()); perr == nil {
		known = make(map[string]bool, len(projects))
		for _, p := range projects {
			known[p.Key] = true
		}
	}
	view := make([]InboxItem, 0, len(items))
	for _, it := range items {
		if known != nil && it.Triage != nil && !known[it.Triage.ProjectKey] {
			tr := *it.Triage
			tr.ProjectKey = ""
			it.Triage = &tr
		}
		view = append(view, itemFor(it))
	}
	return render(c, InboxPage(view))
}

// capture adds an item. From the inbox page the new item is prepended to the
// list; from the sidebar quick-capture (hx-swap=none) only counts refresh.
func (h *Handler) capture(c fiber.Ctx) error {
	item, err := h.inbox.Capture(c.Context(), c.FormValue("content"), thoughtmodel.SourceWeb)
	if err != nil {
		return err
	}
	changed(c)
	return render(c, InboxItemRow(itemFor(item)))
}

func (h *Handler) inboxItem(c fiber.Ctx) error {
	t, err := h.inboxThought(c)
	if err != nil {
		return err
	}
	return render(c, InboxItemRow(itemFor(t)))
}

func (h *Handler) inboxThought(c fiber.Ctx) (*thoughtmodel.Thought, error) {
	items, err := h.inbox.List(c.Context())
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.ID.Hex() == c.Params("id") {
			return it, nil
		}
	}
	return nil, errx.NotFound("inbox item not found")
}

func (h *Handler) processForm(c fiber.Ctx) error {
	t, err := h.inboxThought(c)
	if err != nil {
		return err
	}
	form, err := h.newProcessForm(c, itemFor(t))
	if err != nil {
		return err
	}
	return render(c, ProcessFormTemplate(form))
}

func (h *Handler) newProcessForm(c fiber.Ctx, item InboxItem) (ProcessForm, error) {
	projects, err := h.projects.List(c.Context())
	if err != nil {
		return ProcessForm{}, err
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	f := ProcessForm{Item: item, Title: strings.TrimSpace(strings.SplitN(item.Content, "\n", 2)[0])}
	keys := make(map[string]string, len(projects))
	for _, p := range projects {
		f.Projects = append(f.Projects, Option{Value: p.ID.Hex(), Label: p.Name})
		keys[p.Key] = p.ID.Hex()
	}
	applyTriage(&f, item.triage, keys)
	return f, nil
}

// process creates the task; validation errors re-render the form inline.
func (h *Handler) process(c fiber.Ctx) error {
	var tags []string
	for _, t := range strings.Split(c.FormValue("tags"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	created, err := h.inbox.Process(c.Context(), c.Params("id"), &inbox.ProcessInput{
		ProjectID: c.FormValue("projectID"), Title: c.FormValue("title"),
		DeferUntil: c.FormValue("deferUntil"), DueAt: c.FormValue("dueAt"),
		Flagged: c.FormValue("flagged") == "on", Tags: tags, Someday: c.FormValue("someday") == "on",
	})
	if err != nil {
		var de *errx.Error
		if !errors.As(err, &de) || (de.Kind() != errx.KindValidation && de.Kind() != errx.KindNotFound) {
			return err
		}
		t, tErr := h.inboxThought(c)
		if tErr != nil {
			return tErr
		}
		form, fErr := h.newProcessForm(c, itemFor(t))
		if fErr != nil {
			return fErr
		}
		form.Error, form.Title, form.Tags = de.Error(), c.FormValue("title"), c.FormValue("tags")
		return render(c, ProcessFormTemplate(form))
	}
	changed(c)
	return render(c, ProcessedRow(c.Params("id"), created.ID.Hex(), created.Key, created.Title))
}

func (h *Handler) discard(c fiber.Ctx) error {
	if err := h.inbox.Discard(c.Context(), c.Params("id")); err != nil {
		return err
	}
	changed(c)
	return c.SendString("")
}

// editForm swaps an inbox item for a textarea with its text (HERO-133).
func (h *Handler) editForm(c fiber.Ctx) error {
	t, err := h.inboxThought(c)
	if err != nil {
		return err
	}
	return render(c, InboxEditForm(itemFor(t)))
}

// saveEdit stores the new text and swaps the item row back in. An empty
// text is refused (422, shown by app.js at the top of the form).
func (h *Handler) saveEdit(c fiber.Ctx) error {
	t, err := h.inbox.Edit(c.Context(), c.Params("id"), c.FormValue("content"))
	if err != nil {
		return err
	}
	changed(c)
	return render(c, InboxItemRow(itemFor(t)))
}
