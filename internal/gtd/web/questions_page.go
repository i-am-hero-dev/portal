package web

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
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
	var (
		tasks    []*taskmodel.Task
		snap     *gtd.Snapshot
		filtered []filteredQuestion
	)
	g, ctx := errgroup.WithContext(c.Context())
	g.Go(func() (err error) {
		tasks, err = desk.ListOpenQuestions(ctx)
		return err
	})
	g.Go(func() (err error) {
		snap, err = h.gtd.Snapshot(ctx)
		return err
	})
	g.Go(func() (err error) {
		filtered, err = h.filteredQuestions(ctx)
		return err
	})
	if err := g.Wait(); err != nil {
		return err
	}
	rows := h.taskRows(c.Context(), tasks, snap)
	open := 0
	for _, t := range tasks {
		open += t.OpenQuestions()
	}
	p := ViewPage{
		Title: "Tasks with questions for you", Path: b.path, View: b.view, Count: len(rows),
		Empty:  "No task waits for your answer.",
		Hidden: map[string]string{"questions": "open"},
		Chips:  []FilterChip{{Label: fmt.Sprintf("open questions: %d", open), Href: b.path, Class: "t-s-ink t-chip-x", Active: true}},
	}
	p.Groups = groupByProject(rows, snap)
	p.ShowFiltered, p.Filtered = true, filtered
	return render(c, ViewPageTemplate(p))
}
