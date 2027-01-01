package handlers

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/useragent"
)

// SetSessionApprovals enables the paired runner's pending request exchange and
// the cards on the session page.
func (h *Handler) SetSessionApprovals(s *service.SessionApprovals) { h.approvals = s }

func (h *Handler) sessionApproval(c fiber.Ctx) error {
	noStore(c)
	if h.approvals == nil {
		return runner.ErrRunNotFound
	}
	if len(c.BodyRaw()) > 64<<10 {
		return fiber.ErrRequestEntityTooLarge
	}
	var q proto.ApprovalExchange
	if json.Unmarshal(c.BodyRaw(), &q) != nil {
		return errx.Validation("invalid approval")
	}
	reply, err := h.approvals.Exchange(c.Context(), FromContext(c.Context()), c.Params("id"), &q)
	if err != nil {
		return err
	}
	return c.JSON(reply)
}

// answerApproval is Allow or Deny on an approval card.
func (h *Handler) answerApproval(c fiber.Ctx) error {
	noStore(c)
	if h.approvals == nil || h.reader == nil {
		return runner.ErrRunNotFound
	}
	if err := h.ownPageOnly(c); err != nil {
		return err
	}
	epoch, err := strconv.ParseInt(c.FormValue("epoch"), 10, 64)
	if err != nil {
		return errx.Validation("invalid lease epoch")
	}
	msg := ""
	err = h.approvals.AnswerOnWeb(c.Context(), service.WebAnswer{
		Run: c.Params("id"), Handle: c.FormValue("handle"), Decision: c.FormValue("decision"), Epoch: epoch,
		IP: c.IP(), Device: useragent.Label(c.Get(fiber.HeaderUserAgent)),
	})
	var de *errx.Error
	switch {
	case err == nil:
	case errors.As(err, &de) && de.Kind() == errx.KindConflict:
		msg = de.Error() // the cards below show what is true now
	default:
		return err
	}
	snap, err := h.reader.Read(c.Context(), c.Params("id"), nil)
	if err != nil {
		return err
	}
	d := views.ApprovalsOf(snap, actor.Person(c.Context()))
	if msg != "" {
		d.Message, d.Pressed = msg, c.FormValue("decision")+"-"+c.FormValue("handle")
	}
	return renderHTML(c, views.SessionApprovals(d, false))
}

// ownPageOnly is stricter than the hub-wide origin check, which lets a request
// without origin headers through: approving a command needs proof that our own
// page sent it. HX-Request cannot be set by another site's form.
func (h *Handler) ownPageOnly(c fiber.Ctx) error {
	same := c.Get("Sec-Fetch-Site") == "same-origin"
	if c.Get("Sec-Fetch-Site") == "" {
		base, err := url.Parse(h.baseURL)
		same = err == nil && base.Host != "" && strings.EqualFold(c.Get(fiber.HeaderOrigin), base.Scheme+"://"+base.Host)
	}
	if !same || c.Get("HX-Request") != "true" {
		return errx.Forbidden("open the page in iamhero to do this")
	}
	return nil
}
