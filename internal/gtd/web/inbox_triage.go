// Package web — inbox_triage.go shows the inbox triage's suggestion
// (HERO-315): one dim line under the item, and the process form filled in
// from it. The suggestion was checked against the user's projects and
// tasks when the waiter stored it; it only pre-fills, the owner decides.
package web

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"

	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/errx"
)

// triageHint is the line under an item: "→ XFACTORY · research · someday ·
// looks like XFACTORY-4"; "" when there is no useful suggestion.
func triageHint(t *thoughtmodel.Triage) string {
	if !t.Useful() {
		return ""
	}
	var parts []string
	if t.ProjectKey != "" {
		parts = append(parts, "→ "+t.ProjectKey)
	}
	if len(t.Tags) > 0 {
		parts = append(parts, strings.Join(t.Tags, ", "))
	}
	if t.Someday {
		parts = append(parts, "someday")
	}
	if t.DuplicateOf != "" {
		parts = append(parts, "looks like "+t.DuplicateOf)
	}
	return strings.Join(parts, " · ")
}

// applyTriage fills the process form from the suggestion: its title, its
// project selected, its tags. Fields the suggestion leaves empty keep the
// form's defaults (the item's first line, "choose…").
func applyTriage(f *ProcessForm, t *thoughtmodel.Triage, projectKeys map[string]string) {
	if !t.Useful() {
		return
	}
	if t.Title != "" {
		f.Title = t.Title
	}
	if id, ok := projectKeys[t.ProjectKey]; ok {
		for i := range f.Projects {
			f.Projects[i].Selected = f.Projects[i].Value == id
		}
	}
	f.Tags = strings.Join(t.Tags, ", ")
	f.Reason, f.Someday = t.Reason, t.Someday
	// The key goes into a link: checked again here, not only when stored.
	if taskKeyRe.MatchString(t.DuplicateOf) {
		f.DuplicateOf = t.DuplicateOf
	}
}

var taskKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,19}-[0-9]{1,7}$`)

// addToTask files the item into the suggested duplicate (HERO-315): its
// text becomes a note on that task. The key is checked here and looked up
// in the user's own tasks by the service.
func (h *Handler) addToTask(c fiber.Ctx) error {
	key := c.FormValue("taskKey")
	if !taskKeyRe.MatchString(key) {
		return errx.Validation("not a task key: " + key)
	}
	t, err := h.inbox.AddToTask(c.Context(), c.Params("id"), key)
	if err != nil {
		return err
	}
	changed(c)
	return render(c, AddedRow(c.Params("id"), t.ID.Hex(), t.Key, t.Title))
}

// addToVals is the hx-vals JSON of the Add to button (json.Marshal, never
// string building: CLAUDE.md, no data in attributes by hand).
func addToVals(key string) string {
	b, err := json.Marshal(map[string]string{"taskKey": key})
	if err != nil {
		return "{}"
	}
	return string(b)
}
