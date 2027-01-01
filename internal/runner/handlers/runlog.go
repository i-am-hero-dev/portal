package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/utc"
)

// SetRunLogs enables the run log (HERO-167): the runner's POST of output and
// the task page's log tail. Without it both answer as if no run had a log.
func (h *Handler) SetRunLogs(l runner.RunLogService) { h.logs = l }

// postRunLog takes one chunk of a run's output (runner token). The body is
// the text itself, at most proto.MaxLogChunk bytes: a bigger one is refused
// before it is read into the service. ?replace=1 sets the whole tail.
func (h *Handler) postRunLog(c fiber.Ctx) error {
	if h.logs == nil {
		return runner.ErrRunNotFound
	}
	// The server-wide body limit is 6 MB; this endpoint takes 32 KB. The
	// declared length is checked first, the real length after.
	if n := c.Request().Header.ContentLength(); n > proto.MaxLogChunk {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "log chunk is over 32 KB")
	}
	body := c.Body()
	if len(body) > proto.MaxLogChunk {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "log chunk is over 32 KB")
	}
	replace := c.Query("replace") == "1"
	switch err := h.logs.Append(c.Context(), FromContext(c.Context()), c.Params("id"), body, replace); {
	case errors.Is(err, runner.ErrRateLimited):
		fiberzap.Refused(c, "runlog", "run")
		return fiber.NewError(fiber.StatusTooManyRequests, err.Error())
	case errors.Is(err, runner.ErrLogTooLarge):
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "log chunk is over 32 KB")
	case err != nil:
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// runLogFragment is #task-runlog on the task page: the tail of the task's
// newest run.
func (h *Handler) runLogFragment(c fiber.Ctx) error {
	if h.logs == nil {
		return c.SendString("")
	}
	id, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return errx.NotFound("task not found")
	}
	run, l, err := h.logs.Tail(c.Context(), id)
	if err != nil {
		return err
	}
	return renderHTML(c, views.RunLogFragment(views.RunLogData{TaskID: id.Hex(), Run: run, Log: l, Now: utc.Now()}))
}
