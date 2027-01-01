// Package view — question_handler.go serves the owner's questions: the
// Questions block of the task page and its answer forms; /questions sends
// to the task list of tasks with open questions. Every write goes through the task
// service's QuestionDesk, which lets only the owner answer.
package view

import (
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// QuestionHandler renders and answers a task's questions.
type QuestionHandler struct {
	tasks    task.Service
	desk     task.QuestionDesk
	comments task.CommentService // the answer is also posted as a comment
	releases Releases            // the commits a question asks to approve
	// deliveries says which pull requests are merged (WithDeliveries).
	deliveries DeliveryReader
	log        *zap.Logger
}

// NewQuestionHandler creates the handler; desk is the same task service.
func NewQuestionHandler(tasks task.Service, desk task.QuestionDesk, comments task.CommentService, releases Releases, log *zap.Logger) *QuestionHandler {
	return &QuestionHandler{tasks: tasks, desk: desk, comments: comments, releases: releases, log: log}
}

// RegisterRoutes registers the question routes on a protected group.
func (h *QuestionHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/questions", h.page)
	r.Get("/tasks/:id/questions", h.show)
	r.Post("/tasks/:id/questions/:qid/answer", h.answer)
	r.Post("/tasks/:id/questions/:qid/again", h.again)
}

func (h *QuestionHandler) show(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return h.render(c, t)
}

func (h *QuestionHandler) render(c fiber.Ctx, t *model.Task) error {
	return renderTempl(c, views.QuestionsPanel(h.data(c.Context(), t)))
}

// answer records the owner's answer and posts it as a comment, so the
// agent that asked sees it in get_task's comments and webhooks announce it
// like any other comment. The agent inbox is told by the answer itself
// (to the asking session); the comment is posted without notice so the
// same text does not reach the agent twice. A yes to a question about commits
// approves them first.
func (h *QuestionHandler) answer(c fiber.Ctx) error {
	id, qid := c.Params("id"), c.Params("qid")
	text, accept := c.FormValue("answer"), c.FormValue("accept") == "1"
	asked, err := h.tasks.GetByID(c.Context(), id)
	if err != nil {
		return err
	}
	if accept {
		if err = h.refuseBlocked(c.Context(), asked, qid); err != nil {
			return err
		}
	}
	approved := ""
	if q := asked.Question(qid); q != nil && q.Open() && len(q.Commits) > 0 && (accept || saysApprove(text, len(q.Commits))) {
		if approved, err = h.approve(c.Context(), asked, q, formValues(c, "commit")); err != nil {
			return err
		}
	}
	t, q, err := h.desk.AnswerQuestion(c.Context(), id, qid, text, accept)
	if err != nil {
		return err
	}
	if _, err = h.comments.CreateTyped(task.WithoutNotice(c.Context()), id, strings.TrimSpace(answerComment(q)+"\n\n"+approved), model.CommentNote); err != nil {
		return err
	}
	return h.render(c, t)
}

// formValues are all values of a form field that can come more than once.
func formValues(c fiber.Ctx, name string) []string {
	vals := c.Request().PostArgs().PeekMulti(name)
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, string(v))
	}
	return out
}

// answerComment is the comment an answer leaves: the question and the
// answer, both markdown. Every line of the question is quoted, so a list in it
// does not run into the answer.
func answerComment(q *model.Question) string {
	how := "answered"
	if q.AnsweredWith == model.AnswerRecommended {
		how = "answered: recommendation accepted"
	}
	return fmt.Sprintf("**%s %s**\n\n> %s\n\n%s", q.ID, how, strings.ReplaceAll(q.Text, "\n", "\n> "), q.Answer)
}

// page sends /questions to the task list narrowed to tasks with open
// questions: the questions themselves are answered on each task's page,
// with the task in view.
func (h *QuestionHandler) page(c fiber.Ctx) error {
	return c.Redirect().Status(fiber.StatusSeeOther).To(QuestionsListURL)
}

// QuestionsListURL is the All tasks list of tasks with open questions.
const QuestionsListURL = "/all?questions=open"
