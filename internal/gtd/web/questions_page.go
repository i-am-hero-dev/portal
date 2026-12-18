package web

import (
	"fmt"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
)

// questionsParam reports whether /all should list the tasks with open
// questions (?questions=open, the "questions" link of the views list).
func (h *Handler) questionsParam(c fiber.Ctx, b builtin) (task.QuestionDesk, bool) {
	desk, ok := h.tasks.(task.QuestionDesk)
	if !ok || b.view != gtd.ViewAll || c.Query("questions") != "open" {
		return nil, false
	}
	return desk, true
}

// questionsPage is the All tasks page narrowed to tasks whose questions
// wait for the owner, with the same rows and groups as every list. The
// questions are answered on the task page, next to the task.
func (h *Handler) questionsPage(c fiber.Ctx, b builtin, desk task.QuestionDesk) error {
	tasks, err := desk.ListOpenQuestions(c.Context())
	if err != nil {
		return err
	}
	snap, err := h.gtd.Snapshot(c.Context())
	if err != nil {
		return err
	}
	rows := make([]TaskRow, 0, len(tasks))
	open := 0
	for _, t := range tasks {
		rows = append(rows, rowFor(t, snap))
		open += t.OpenQuestions()
	}
	h.addSubtaskCounts(c.Context(), rows)
	h.addLiveness(c.Context(), rows)
	h.addDelivery(c.Context(), rows)
	p := ViewPage{
		Title: "Tasks with questions for you", Path: b.path, View: b.view, Count: len(rows),
		Empty:  "No task waits for your answer.",
		Hidden: map[string]string{"questions": "open"},
		Chips:  []FilterChip{{Label: fmt.Sprintf("open questions: %d", open), Href: b.path, Class: "t-s-ink t-chip-x", Active: true}},
	}
	p.Groups = groupByProject(rows, snap)
	return render(c, ViewPageTemplate(p))
}
