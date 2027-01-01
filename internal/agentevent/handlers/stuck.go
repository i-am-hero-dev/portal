package handlers

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/pkg/errx"
)

// StuckActions are the owner's answers to a session estimated stuck.
type StuckActions interface {
	Nudge(ctx context.Context, sessionID, taskKey string) error
	ReleaseTask(ctx context.Context, sessionID, taskKey string) error
}

// WithStuckActions turns on the nudge and release buttons of stuck rows.
func (h *AllSessionsHandler) WithStuckActions(a StuckActions) *AllSessionsHandler {
	h.stuck = a
	return h
}

// stuckAction runs one action on the session named in the URL. The task key
// comes from the form the owner saw; the service refuses it when the session
// no longer holds that task. The answer is the refreshed details, so they
// show what is true now. Only an htmx request is accepted: a form posted
// from another site must not be able to message a session.
func (h *AllSessionsHandler) stuckAction(c fiber.Ctx, notice string, do func(a StuckActions, sid, key string) error) error {
	if h.stuck == nil {
		return errx.NotFound("stuck-session actions are not configured")
	}
	if c.Get("HX-Request") != "true" {
		return errx.Forbidden("this action runs from the Sessions page")
	}
	sid := c.Params("sid")
	if !sessionIDRe.MatchString(sid) {
		return errx.Validation("invalid session id")
	}
	key := c.FormValue("task")
	if err := do(h.stuck, sid, key); err != nil {
		return err
	}
	return h.answer(c, sid, func(v *views.AllSessionsView) { v.Notice = fmt.Sprintf(notice, key, sid) })
}

func (h *AllSessionsHandler) nudge(c fiber.Ctx) error {
	return h.stuckAction(c, "Nudge sent to the session holding %s (%.8s). It is not a promise it answers: look for its reply below.", func(a StuckActions, sid, key string) error {
		return a.Nudge(c.Context(), sid, key)
	})
}

func (h *AllSessionsHandler) releaseStuck(c fiber.Ctx) error {
	return h.stuckAction(c, "Released %s from session %.8s.", func(a StuckActions, sid, key string) error {
		return a.ReleaseTask(c.Context(), sid, key)
	})
}
