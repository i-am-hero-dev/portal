package handlers

import (
	"context"
	"errors"
	"strconv"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/useragent"
)

// sendMessage is Send on the session page.
func (h *Handler) sendMessage(c fiber.Ctx) error {
	return h.sendCommand(c, (*service.SessionCommands).SendOnWeb, func(d views.MessagesData, _ views.ApprovalsData) templ.Component {
		if d.Error != "" {
			// Nothing was sent: the text goes back to its field, also when
			// the session has just ended.
			d.Compose, d.Draft = true, c.FormValue("text")
		}
		return views.SessionSent(d)
	})
}

// retrySession is Retry on the session page, in the messages panel or next to
// the requests the lost agent left.
func (h *Handler) retrySession(c fiber.Ctx) error {
	return h.sendCommand(c, (*service.SessionCommands).RetryOnWeb, func(d views.MessagesData, a views.ApprovalsData) templ.Component {
		d.Compose = false // its field is not part of this answer
		inApprovals := c.FormValue("from") == "approvals"
		if inApprovals { // the reason stands where the button was pressed
			if a.Lost {
				a.Retry.Error = d.Error
			} else {
				a.Message, a.Pressed = d.Error, "approvals-retry-button"
			}
		}
		return views.SessionRetried(d, a, inApprovals)
	})
}

// sendCommand queues one command and answers with what is true now. A refusal
// is shown in the panel, next to the button that was pressed.
func (h *Handler) sendCommand(c fiber.Ctx, send func(*service.SessionCommands, context.Context, service.WebCommand) error, draw func(views.MessagesData, views.ApprovalsData) templ.Component) error {
	noStore(c)
	if h.commands == nil || h.reader == nil {
		return runner.ErrRunNotFound
	}
	if err := h.ownPageOnly(c); err != nil {
		return err
	}
	epoch, err := strconv.ParseInt(c.FormValue("epoch"), 10, 64)
	if err != nil {
		return errx.Validation("invalid lease epoch")
	}
	err = send(h.commands, c.Context(), service.WebCommand{
		Run: c.Params("id"), ID: c.FormValue("id"), Text: c.FormValue("text"), Epoch: epoch,
		IP: c.IP(), Device: useragent.Label(c.Get(fiber.HeaderUserAgent)),
	})
	var de *errx.Error
	msg := ""
	switch {
	case err == nil:
	case errors.As(err, &de) && de.Kind() == errx.KindConflict:
		msg = de.Error()
	default:
		return err
	}
	snap, err := h.reader.Read(c.Context(), c.Params("id"), nil)
	if err != nil {
		return err
	}
	who := actor.Person(c.Context())
	d := views.MessagesOf(snap, who)
	d.Error = msg
	return renderHTML(c, draw(d, views.ApprovalsOf(snap, who)))
}
