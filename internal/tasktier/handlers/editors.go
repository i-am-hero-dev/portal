package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/views"
)

// projectView builds the editor of a project's set. text is what to show; ""
// means the set stored now (the project's own, else a copy of the user's to
// start from).
func (h *Handler) projectView(c fiber.Ctx, text string) (*views.EditorView, error) {
	p, err := h.project(c)
	if err != nil {
		return nil, err
	}
	a, err := h.sets.Active(c.Context(), p.ID)
	if err != nil {
		return nil, err
	}
	v := &views.EditorView{ProjectID: p.ID.Hex(), ProjectKey: p.Key, ProjectName: p.Name, Active: &a, Text: text}
	for _, l := range a.Levels {
		if l.Source == tasktier.SourceProject {
			v.HasProjectSet = l.Present
		}
	}
	if v.Text != "" {
		return v, nil
	}
	set, err := h.projectSetOrUser(c, v.HasProjectSet, &a)
	if err != nil {
		return nil, err
	}
	v.Text = string(tasktier.MarshalYAML(set))
	return v, nil
}

// projectSetOrUser returns the set the editor starts from: the project's own
// when it has one, else the user's, so "edit" begins from something sensible.
func (h *Handler) projectSetOrUser(c fiber.Ctx, has bool, a *tasktier.Active) (tasktier.Set, error) {
	if has && a.Source == tasktier.SourceProject {
		return a.Set, nil
	}
	return h.sets.UserSet(c.Context())
}

func (h *Handler) projectPage(c fiber.Ctx) error {
	v, err := h.projectView(c, "")
	if err != nil {
		return err
	}
	return render(c, views.EditorPage(withCheck(v)))
}

func (h *Handler) projectSave(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	text := c.FormValue("text")
	issues, err := h.sets.SaveProject(c.Context(), p.ID, text)
	if err != nil {
		return err
	}
	v, err := h.projectView(c, text)
	if err != nil {
		return err
	}
	v.Issues, v.Text = issues, text // keep what was typed, even when it was refused
	if len(issues) == 0 {
		v.Notice = "Saved. This project's own set is in force unless the repo has a tier.yaml."
	}
	return render(c, views.Editor(withCheck(v)))
}

func (h *Handler) projectCopy(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	if err = h.sets.CopyUserToProject(c.Context(), p.ID); err != nil {
		return err
	}
	c.Set("HX-Redirect", "/projects/"+p.ID.Hex()+"/tiers")
	return c.SendStatus(fiber.StatusOK)
}

func (h *Handler) projectClear(c fiber.Ctx) error {
	p, err := h.project(c)
	if err != nil {
		return err
	}
	if err = h.sets.ClearProject(c.Context(), p.ID); err != nil {
		return err
	}
	c.Set("HX-Redirect", "/projects/"+p.ID.Hex()+"/tiers")
	return c.SendStatus(fiber.StatusOK)
}

func (h *Handler) userView(c fiber.Ctx, text string) (*views.EditorView, error) {
	v := &views.EditorView{Text: text}
	if text != "" {
		return v, nil
	}
	set, err := h.sets.UserSet(c.Context())
	if err != nil {
		return nil, err
	}
	v.Text = string(tasktier.MarshalYAML(set))
	return v, nil
}

func (h *Handler) userPage(c fiber.Ctx) error {
	v, err := h.userView(c, "")
	if err != nil {
		return err
	}
	return render(c, views.EditorPage(withCheck(v)))
}

func (h *Handler) userSave(c fiber.Ctx) error {
	text := c.FormValue("text")
	issues, err := h.sets.SaveUser(c.Context(), text)
	if err != nil {
		return err
	}
	v, err := h.userView(c, text)
	if err != nil {
		return err
	}
	v.Issues, v.Text = issues, text
	if len(issues) == 0 {
		v.Notice = "Saved."
	}
	return render(c, views.Editor(withCheck(v)))
}

func (h *Handler) userReset(c fiber.Ctx) error {
	if err := h.sets.ResetUser(c.Context()); err != nil {
		return err
	}
	c.Set("HX-Redirect", "/settings/tiers")
	return c.SendStatus(fiber.StatusOK)
}
