package page

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
)

// AnswerIn is the body of POST /t/:key/pages/:id/answers.
type AnswerIn struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// AnswersOut is the answer of GET /t/:key/pages/:id/answers: field id to value.
type AnswersOut struct {
	PageID  string            `json:"page_id"`
	Version int               `json:"version"`
	Answers map[string]string `json:"answers"`
}

// maxAnswerBody is the largest request body read for one answer: a value of
// MaxValueBytes with JSON escaping (up to 6 bytes per character) plus the field.
const maxAnswerBody = 6*MaxValueBytes + 512

// pageOfTask loads the page :id and checks that it belongs to the task :key
// and that the caller may see that task. The page id comes from the URL the
// task page's own script built from the iframe's data attributes, never from a
// message of the page, and a page of another task answers 404.
func (h *Handler) pageOfTask(c fiber.Ctx) (*Page, error) {
	if h.taskByKey == nil {
		return nil, ErrNotFound
	}
	taskID, err := h.taskByKey(c.Context(), c.Params("key"))
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Get(c.Context(), c.Params("id"))
	if err != nil {
		return nil, err
	}
	if p.TaskID != taskID {
		return nil, ErrNotYours
	}
	return p, nil
}

// postAnswer stores one field value typed into the page.
func (h *Handler) postAnswer(c fiber.Ctx) error {
	p, err := h.pageOfTask(c)
	if err != nil {
		return err
	}
	if len(c.Body()) > maxAnswerBody {
		return ErrValue
	}
	var in AnswerIn
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation(`send JSON {"field": "...", "value": "..."}`)
	}
	if err := h.svc.SaveAnswer(c.Context(), p, in.Field, in.Value); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// getAnswers returns the saved answers, so the page can show them again when
// it is reopened.
func (h *Handler) getAnswers(c fiber.Ctx) error {
	p, err := h.pageOfTask(c)
	if err != nil {
		return err
	}
	list, err := h.svc.Answers(c.Context(), p)
	if err != nil {
		return err
	}
	out := AnswersOut{PageID: p.ID.Hex(), Version: p.Version, Answers: make(map[string]string, len(list))}
	for _, a := range list {
		out.Answers[a.FieldID] = a.Value
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(out)
}
