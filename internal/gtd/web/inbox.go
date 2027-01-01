// Package web — inbox.go serves the inbox page: capture, process, discard.
package web

import (
	"cmp"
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
	// Link is the address at the end of a note that iamhero wrote itself, and
	// LinkText the line before it. They are not in Content then.
	Link, LinkText string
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
	Someday, Flagged          bool
	// What was typed, when the form comes back with an error.
	DeferDate, DeferReason, DueDate string
}

// inboxSkip is the data-skip-while value of the live list: no refresh, not even by
// the freshness dot, while an item is being edited or made into a task, or while
// its form is on the way.
const inboxSkip = "gtd-changed fresh-refresh|any|#inbox-live form, #inbox-live [hx-get].htmx-request"

func itemFor(t *thoughtmodel.Thought) InboxItem {
	it := InboxItem{ID: t.ID.Hex(), Content: t.Content, Source: string(t.Source), Age: t.CreatedAt.Format("Jan 2 15:04"), triage: t.Triage}
	if at := strings.LastIndexAny(t.Content, " \n") + 1; t.IsNotice() && (strings.HasPrefix(t.Content[at:], "https://") || strings.HasPrefix(t.Content[at:], "http://")) {
		text := strings.TrimSpace(t.Content[:at])
		line := strings.LastIndexByte(text, '\n') + 1
		it.Content, it.Link, it.LinkText = strings.TrimSpace(text[:line]), t.Content[at:], cmp.Or(strings.TrimSuffix(text[line:], ":"), t.Content[at:])
	}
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

// inboxItem is the row again after Cancel. An item that went away meanwhile gives
// nothing, so its form closes and the list goes on refreshing.
func (h *Handler) inboxItem(c fiber.Ctx) error {
	t, err := h.inboxThought(c)
	if isNotFound(err) {
		return gone(c)
	}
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
	form, err := h.newProcessForm(c, t)
	if err != nil {
		return err
	}
	return render(c, ProcessFormTemplate(form))
}

func (h *Handler) newProcessForm(c fiber.Ctx, t *thoughtmodel.Thought) (ProcessForm, error) {
	projects, err := h.projects.List(c.Context())
	if err != nil {
		return ProcessForm{}, err
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	item := itemFor(t)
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
		DeferUntil: c.FormValue("deferUntil"), DeferReason: c.FormValue("deferReason"), DueAt: c.FormValue("dueAt"),
		Flagged: c.FormValue("flagged") == "on", Tags: tags, Someday: c.FormValue("someday") == "on",
	})
	if err != nil {
		var de *errx.Error
		if !errors.As(err, &de) || (de.Kind() != errx.KindValidation && de.Kind() != errx.KindNotFound) {
			return err
		}
		if de.Field() != "" {
			return err // app.js shows it at the field; the form stays as typed
		}
		t, tErr := h.inboxThought(c)
		if tErr != nil {
			return tErr
		}
		form, fErr := h.newProcessForm(c, t)
		if fErr != nil {
			return fErr
		}
		form.Error, form.Title, form.Tags = de.Error(), c.FormValue("title"), c.FormValue("tags")
		form.DeferDate, form.DeferReason, form.DueDate = c.FormValue("deferUntil"), c.FormValue("deferReason"), c.FormValue("dueAt")
		form.Flagged, form.Someday = c.FormValue("flagged") == "on", c.FormValue("someday") == "on"
		for i := range form.Projects {
			form.Projects[i].Selected = form.Projects[i].Value == c.FormValue("projectID")
		}
		return render(c, ProcessFormTemplate(form))
	}
	changed(c)
	return render(c, InboxSaid(c.Params("id"), "created", created.ID.Hex(), created.Key, created.Title))
}

func (h *Handler) discard(c fiber.Ctx) error {
	// An item that somebody else took away already is what was asked for.
	if err := h.inbox.Discard(c.Context(), c.Params("id")); err != nil && !isNotFound(err) {
		return err
	}
	return gone(c)
}

// gone answers with nothing in place of the row.
func gone(c fiber.Ctx) error {
	changed(c)
	return c.SendString("")
}

// editForm swaps an inbox item for a textarea with its text (HERO-133).
func (h *Handler) editForm(c fiber.Ctx) error {
	t, err := h.inboxThought(c)
	if err != nil {
		return err
	}
	it := itemFor(t)
	it.Content = t.Content // the link is a part of the text
	return render(c, InboxEditForm(it))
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
