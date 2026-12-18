// Package assistant — goals_handler.go serves the goals chat of a project:
// GET renders the conversation panel, POST runs an interview turn and
// streams it (the same app.js code as the task assistant).
package assistant

import (
	"github.com/gofiber/fiber/v3"
)

// goalsHint tells the owner what the chat is for.
const goalsHint = "· interviews you about why the project exists, then proposes the PRD as a draft"

func (h *Handler) goalsPanel(c fiber.Ctx) error {
	p, msgs, err := h.svc.GoalsHistory(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	id := p.ID.Hex()
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Panel(PanelData{
		TaskID: id, Messages: msgs, Enabled: h.svc.GoalsEnabled(),
		URL: "/projects/" + id + "/goals/chat", Title: "Goals chat", Hint: goalsHint, NoFiles: true,
	}).Render(c.Context(), c)
}

func (h *Handler) goalsTurn(c fiber.Ctx) error {
	if !h.svc.GoalsEnabled() {
		return ErrGoalsOff
	}
	projectID, text := c.Params("id"), c.FormValue("message")
	ctx := c.Context()
	return stream(c, func(emit func(*Message)) error {
		return h.svc.GoalsTurn(ctx, projectID, text, emit)
	})
}
