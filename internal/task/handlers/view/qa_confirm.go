package view

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// shownFindings are the QA findings that the form sends back as seen by the person.
func shownFindings(c fiber.Ctx) []taskmodel.QABlocker {
	var out []taskmodel.QABlocker
	for _, v := range c.Request().PostArgs().PeekMulti("qa") {
		number, key, ok := strings.Cut(string(v), ":")
		if round, err := strconv.Atoi(number); ok && err == nil {
			out = append(out, taskmodel.QABlocker{Round: round, Key: key})
		}
	}
	return out
}

// qaRefusal is the message and the whole current list of a close that QA findings refused.
func qaRefusal(err error, shown []taskmodel.QABlocker) (msg string, blockers []taskmodel.QABlocker, ok bool) {
	var qa *task.QAFindingsError
	if !errors.As(err, &qa) {
		return "", nil, false
	}
	msg = "Epic QA findings keep this task open. Closing over them confirms exactly the list below."
	if len(shown) > 0 {
		msg = "The findings changed. This is the whole list now."
	}
	return msg, qa.Blockers, true
}

// asksAgain marks a refusal whose body is the form that asks the person again: it is a 409, and
// static/js/handlers.js swaps it in although htmx drops the body of an error by default.
func asksAgain(c fiber.Ctx) {
	c.Status(fiber.StatusConflict)
	c.Set("X-Confirm-Form", "1")
}

// renderQAConfirm asks on the task as it is now: a refused close may have moved it, and
// that decides whether the retry is a direct close that needs its explanation.
func (h *Handler) renderQAConfirm(c fiber.Ctx, ask views.StatusConfirm) error {
	cur, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if ask.AskWhy, err = h.needsDirectClose(c.Context(), cur); err != nil {
		return err
	}
	item := views.FromModel(cur)
	ask.Yes = "Close over " + views.CountFindings(len(ask.QA))
	asksAgain(c)
	return renderTempl(c, views.TaskStatusConfirm(item, ask))
}
