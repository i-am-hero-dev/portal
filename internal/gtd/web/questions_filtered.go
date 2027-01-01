package web

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// filteredQuestion is one question the sorting sent back to its agent.
type filteredQuestion struct {
	TaskID, Key, Title string
	Q                  model.Question
}

// domID is the id of a link or button of the row: with it the control keeps the
// keyboard's place when the panel refreshes.
func (f *filteredQuestion) domID(what string) string { return what + "-" + f.TaskID + "-" + f.Q.ID }

func (f *filteredQuestion) takeURL() string {
	return "/tasks/" + f.TaskID + "/questions/" + f.Q.ID + "/take"
}

// sameAsURL links the question this one repeats, "" when it repeats none.
func (f *filteredQuestion) sameAsURL() string {
	if f.Q.Triage.Decision != model.TriageDuplicate || f.Q.Triage.DuplicateTask == "" {
		return ""
	}
	return "/t/" + url.PathEscape(f.Q.Triage.DuplicateTask)
}

// filteredQuestions lists the returned questions, newest decision first.
func (h *Handler) filteredQuestions(ctx context.Context) ([]filteredQuestion, error) {
	desk, ok := h.tasks.(task.FilteredQuestions)
	if !ok {
		return nil, nil
	}
	tasks, err := desk.ListReturnedQuestions(ctx)
	if err != nil {
		return nil, err
	}
	var out []filteredQuestion
	for _, t := range tasks {
		for i := range t.Questions {
			if q := &t.Questions[i]; q.Returned() {
				out = append(out, filteredQuestion{TaskID: t.ID.Hex(), Key: t.Key, Title: t.Title, Q: *q})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b filteredQuestion) int {
		return cmp.Or(b.Q.Triage.At.Compare(a.Q.Triage.At), cmp.Compare(a.Key, b.Key))
	})
	return out, nil
}

// filteredPanel answers with the panel alone: its own refresh.
func (h *Handler) filteredPanel(c fiber.Ctx) error {
	list, err := h.filteredQuestions(c.Context())
	if err != nil {
		return err
	}
	return render(c, FilteredQuestions(list))
}

// takeQuestion moves one returned question to the owner's questions. The list
// above and the sidebar count follow by gtd-changed.
func (h *Handler) takeQuestion(c fiber.Ctx) error {
	desk, ok := h.tasks.(task.FilteredQuestions)
	if !ok {
		return task.ErrTaskNotFound
	}
	if err := desk.TakeQuestion(c.Context(), c.Params("id"), c.Params("qid")); err != nil {
		return err
	}
	changed(c)
	return h.filteredPanel(c)
}

// showQuestions is the line that opens the list.
func showQuestions(n int) string {
	if n == 1 {
		return "show 1 question"
	}
	return fmt.Sprintf("show %d questions", n)
}

// filteredTrigger refreshes the panel on every push, also while one of its
// buttons has the focus: nothing is typed in it, and an old row would offer a
// question that is gone.
const filteredTrigger = "gtd-changed from:body, fresh-refresh, poll-offline-5m from:body"
