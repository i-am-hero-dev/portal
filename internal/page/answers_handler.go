package page

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
)

// AnswerIn is the body of POST /t/:key/pages/:id/answers.
type AnswerIn struct {
	Field string `json:"field"`
	Value string `json:"value"`
	// Version is the page version the frame was opened on. A save without
	// it, or on a version replaced since, is refused: it would otherwise
	// land on the new version, whose fields may mean something else.
	Version int `json:"version"`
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
	if in.Version != p.Version {
		return ErrPageReplaced
	}
	if err := h.svc.SaveAnswer(c.Context(), p, in.Field, in.Value); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// FieldsIn is the body of POST /t/:key/pages/:id/fields.
type FieldsIn struct {
	Version int      `json:"version"`
	Fields  []string `json:"fields"`
}

// maxFieldsBody fits MaxFields ids of 64 characters with quotes and commas.
const maxFieldsBody = 67*MaxFields + 512

// postFields stores the field ids the open page reported.
func (h *Handler) postFields(c fiber.Ctx) error {
	p, err := h.pageOfTask(c)
	if err != nil {
		return err
	}
	if len(c.Body()) > maxFieldsBody {
		return ErrFields
	}
	var in FieldsIn
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation(`send JSON {"version": 1, "fields": ["..."]}`)
	}
	if in.Version != p.Version {
		return ErrPageReplaced
	}
	if err := h.svc.ReportFields(c.Context(), p, in.Fields); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// getAnswers returns the saved answers (?v= of an old version), so the page can show them again when
// it is reopened.
func (h *Handler) getAnswers(c fiber.Ctx) error {
	p, err := h.pageOfTask(c)
	if err != nil {
		return err
	}
	if p, err = p.atQuery(c.Query("v")); err != nil {
		return err
	}
	set, err := h.svc.AnswerSet(c.Context(), p)
	if err != nil {
		return err
	}
	out := AnswersOut{PageID: p.ID.Hex(), Version: p.Version, Answers: make(map[string]string, len(set.Answers))}
	for _, a := range set.Answers {
		out.Answers[a.FieldID] = a.Value
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(out)
}
