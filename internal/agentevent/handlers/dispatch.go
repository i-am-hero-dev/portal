package handlers

import (
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/pkg/errx"
)

// dispatch submits a job and returns its status panel immediately.
func (h *AllSessionsHandler) dispatch(c fiber.Ctx) error {
	if h.dispatcher == nil {
		return errx.NotFound("the dispatcher is not configured")
	}
	job, err := h.dispatcher.Start(c.Context(), c.FormValue("instruction"), bson.NilObjectID) // the owner reaches every session
	if err != nil {
		return err
	}
	c.Status(fiber.StatusAccepted)
	return h.renderDispatch(c, job, true)
}

func (h *AllSessionsHandler) dispatchStatus(c fiber.Ctx) error {
	if h.dispatcher == nil {
		return errx.NotFound("the dispatcher is not configured")
	}
	job, err := h.dispatcher.Status(c.Context(), c.Params("dispatchID"))
	if err != nil && c.Get("HX-Request") == "true" && errx.HTTPStatus(err) == fiber.StatusNotFound {
		return h.renderDispatch(c, &dispatch.Job{State: dispatch.Failed, Result: &dispatch.Result{
			Reply: "This dispatch is no longer available.",
		}}, false)
	}
	if err != nil {
		return err
	}
	return h.renderDispatch(c, job, false)
}

func (h *AllSessionsHandler) renderDispatch(c fiber.Ctx, job *dispatch.Job, includeForm bool) error {
	v := views.DispatchView{Failed: job.State == dispatch.Failed}
	if job.State == dispatch.Pending {
		v.JobID, v.Reply = job.ID.Hex(), "Dispatch queued."
	}
	if res := job.Result; res != nil {
		v.Reply = res.Reply
		for _, x := range res.Sent {
			v.Sent = append(v.Sent, views.DispatchSent{SessionID: x.SessionID, Machine: x.Machine, TaskKey: x.TaskKey, Text: x.Text})
		}
	}
	if v.Failed && v.Reply == "" {
		v.Reply = "The dispatch did not finish. Check the sessions before trying again."
	}
	if len(v.Sent) > 0 {
		c.Set("HX-Trigger", "sessions-sent")
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Content-Type", "text/html; charset=utf-8")
	if includeForm {
		return views.DispatchPanel(v).Render(c.Context(), c.Response().BodyWriter())
	}
	return views.DispatchResult(v).Render(c.Context(), c.Response().BodyWriter())
}
