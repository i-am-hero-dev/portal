// Package view — question_handler.go serves the owner's questions: the
// Questions block of the task page and its answer forms; /questions sends
// to the task list of tasks with open questions. Every write goes through the task
// service's QuestionDesk, which lets only the owner answer.
package view

import (
	"fmt"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
)

// QuestionHandler renders and answers a task's questions.
type QuestionHandler struct {
	tasks    task.Service
	desk     task.QuestionDesk
	comments task.CommentService // the answer is also posted as a comment
}

// NewQuestionHandler creates the handler; desk is the same task service.
func NewQuestionHandler(tasks task.Service, desk task.QuestionDesk, comments task.CommentService) *QuestionHandler {
	return &QuestionHandler{tasks: tasks, desk: desk, comments: comments}
}

// RegisterRoutes registers the question routes on a protected group.
func (h *QuestionHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/questions", h.page)
	r.Get("/tasks/:id/questions", h.show)
	r.Post("/tasks/:id/questions/:qid/answer", h.answer)
}

func (h *QuestionHandler) show(c fiber.Ctx) error {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.QuestionsPanel(views.NewQuestionsData(t)))
}

// answer records the owner's answer and posts it as a comment, so the
// agent that asked sees it in get_task's comments and webhooks announce it
// like any other comment. The agent inbox is told by the answer itself
// (to the asking session); the comment is posted without notice so the
// same text does not reach the agent twice.
func (h *QuestionHandler) answer(c fiber.Ctx) error {
	id, qid := c.Params("id"), c.Params("qid")
	t, q, err := h.desk.AnswerQuestion(c.Context(), id, qid, c.FormValue("answer"), c.FormValue("accept") == "1")
	if err != nil {
		return err
	}
	if _, err = h.comments.CreateTyped(task.WithoutNotice(c.Context()), id, answerComment(q), model.CommentNote); err != nil {
		return err
	}
	c.Set("HX-Trigger", "task-changed, gtd-changed") // comments and the nav badge
	return renderTempl(c, views.QuestionsPanel(views.NewQuestionsData(t)))
}

// answerComment is the comment an answer leaves: the question and the
// answer quoted as text (markdown renders it escaped).
func answerComment(q *model.Question) string {
	how := "answered"
	if q.AnsweredWith == model.AnswerRecommended {
		how = "answered: recommendation accepted"
	}
	return fmt.Sprintf("**%s %s**\n\n> %s\n\n%s", q.ID, how, q.Text, q.Answer)
}

// page sends /questions to the task list narrowed to tasks with open
// questions: the questions themselves are answered on each task's page,
// with the task in view.
func (h *QuestionHandler) page(c fiber.Ctx) error {
	return c.Redirect().Status(fiber.StatusSeeOther).To(QuestionsListURL)
}

// QuestionsListURL is the All tasks list of tasks with open questions.
const QuestionsListURL = "/all?questions=open"
