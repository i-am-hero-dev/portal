// Package web — tags_row.go serves the tags row of the task page: the chips
// with their remove buttons and the add field (views.TaskTags). It used to
// sit in the schedule editor under "contexts"; tags are a field of the task,
// like type and priority, so they live next to those.
package web

import (
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/apps/assets/layouts"
	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
)

func (h *Handler) registerTagsRowRoutes(r fiber.Router) {
	r.Get("/tasks/:id/tags", h.tagsRow)
	r.Post("/tasks/:id/tags", h.tagsRowAdd)
	r.Delete("/tasks/:id/tags/*", h.tagsRowRemove) // "*": nested keys contain "/"
}

// tagsRow draws the row for the task in the URL.
func (h *Handler) tagsRow(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return render(c, taskviews.TaskTags(tagsView(t)))
}

// tagsRowAdd adds "key" or "key:value" and returns the row again. A bad tag
// is returned as the error itself (422 with the message): the page shows it
// above the field and keeps what was typed.
func (h *Handler) tagsRowAdd(c fiber.Ctx) error {
	key, value, _ := strings.Cut(c.FormValue("tag"), ":")
	t, err := h.tasks.SetTag(c.Context(), c.Params("id"), key, value)
	if err != nil {
		return err
	}
	changed(c)
	return render(c, taskviews.TaskTags(tagsView(t)))
}

// tagsRowRemove removes one value (?value=) or, without it, the whole key.
// The value travels in the query: it is free text and may contain "/".
func (h *Handler) tagsRowRemove(c fiber.Ctx) error {
	t, err := h.tasks.RemoveTag(c.Context(), c.Params("id"), tagRef(c.Params("*"), c.Query("value")))
	if err != nil {
		return err
	}
	changed(c)
	return render(c, taskviews.TaskTags(tagsView(t)))
}

// tagsView turns the task's tags into chips. The URLs are built here so the
// template never concatenates user text into a path (PathEscape for the
// key, QueryEscape for values).
func tagsView(t *taskmodel.Task) taskviews.TagsView {
	id := t.ID.Hex()
	v := taskviews.TagsView{TaskID: id, Tags: make([]taskviews.TagChip, 0, len(t.Tags))}
	for _, tag := range t.Tags {
		rm := "/tasks/" + id + "/tags/" + escapeKeyPath(tag.Key)
		if tag.Value != "" {
			rm += "?value=" + url.QueryEscape(tag.Value)
		}
		v.Tags = append(v.Tags, taskviews.TagChip{
			Label:     tagLabel(tag),
			Class:     layouts.TagClass(tag.Key),
			FilterURL: "/next?tag=" + url.QueryEscape(tagLabel(tag)),
			RemoveURL: rm,
		})
	}
	return v
}

// escapeKeyPath escapes each level of a nested key ("errands/hardware")
// but keeps the "/" between levels, which the delete route matches as "*".
func escapeKeyPath(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}
