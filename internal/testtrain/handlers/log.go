// Package handlers serves the output of a test job.
package handlers

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/errx"
)

// Tasks loads a task that the caller may see.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Jobs loads a test job of the caller's tenant.
type Jobs interface {
	Job(ctx context.Context, id string) (*testtrain.Job, error)
}

// Handler serves GET /test-jobs/:id.
type Handler struct {
	Tasks Tasks
	Jobs  Jobs
}

// RegisterRoutes adds the route to the session group.
func (h *Handler) RegisterRoutes(r fiber.Router) { r.Get("/test-jobs/:id", h.output) }

// output is the end of what the tests printed, as plain text: a program under test wrote
// it. Only a person who sees one of the job's tasks may read it.
func (h *Handler) output(c fiber.Ctx) error {
	j, err := h.Jobs.Job(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.sees(c.Context(), j); err != nil {
		return err
	}
	c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	head := j.Kind + " tests of " + j.Repo + " at " + j.SHA + ": " + j.State + "\n"
	if j.Reason != "" {
		head += j.Reason + "\n"
	}
	return c.SendString(head + "\n" + j.Log)
}

func (h *Handler) sees(ctx context.Context, j *testtrain.Job) error {
	for _, id := range j.TaskIDs {
		_, err := h.Tasks.GetByID(ctx, id.Hex())
		if err == nil {
			return nil
		}
		var no *errx.Error
		if !errors.As(err, &no) || (no.Kind() != errx.KindNotFound && no.Kind() != errx.KindForbidden) {
			return err
		}
	}
	return testtrain.ErrNoJob
}
