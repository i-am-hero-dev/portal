// Package feedback — handler.go serves Settings → Feedback. Everyone sees
// their own agents' reports with the developers' replies; developers (the
// FEEDBACK_ADMIN_EMAILS allowlist) see every account's reports and reply.
// That allowlist is the whole "admin": no separate admin pages.
package feedback

import (
	"context"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// EmailLookup returns the email of a signed-in user id.
type EmailLookup func(ctx context.Context, userID string) (string, error)

// Handler renders the feedback page.
type Handler struct {
	svc    *Service
	email  EmailLookup
	admins []string // lower-case developer emails
}

// NewHandler creates the handler. admins may be empty (nobody replies).
func NewHandler(svc *Service, email EmailLookup, admins []string) *Handler {
	norm := make([]string, 0, len(admins))
	for _, a := range admins {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			norm = append(norm, a)
		}
	}
	return &Handler{svc: svc, email: email, admins: norm}
}

// RegisterRoutes mounts the page on the protected (session) group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/settings/feedback", h.page)
	r.Post("/settings/feedback/:id/reply", h.reply)
	h.registerSendRoutes(r)
}

// developer returns the signed-in developer's email, or "" for everyone
// else (and for API tokens: replying needs a browser session).
func (h *Handler) developer(c fiber.Ctx) string {
	uid := authmw.GetUserIDFromSession(c)
	// An area-limited session is never a developer, even for an allow-listed
	// e-mail: developer access reads every account's reports (HERO-351).
	if uid == "" || len(h.admins) == 0 || areascope.From(c.Context()) != nil {
		return ""
	}
	addr, err := h.email(c.Context(), uid)
	if err != nil {
		return ""
	}
	addr = strings.ToLower(addr)
	if slices.Contains(h.admins, addr) {
		return addr
	}
	return ""
}

func (h *Handler) page(c fiber.Ctx) error {
	dev := h.developer(c)
	var items []*Item
	var err error
	if dev != "" {
		items, err = h.svc.ListAll(c.Context())
	} else {
		items, err = h.svc.List(c.Context())
	}
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Page(PageData{Items: items, Developer: dev != ""}).Render(c.Context(), c)
}

// reply stores a developer's status + answer and re-renders the page.
func (h *Handler) reply(c fiber.Ctx) error {
	dev := h.developer(c)
	if dev == "" {
		return errx.Forbidden("only iamhero developers can reply to feedback")
	}
	if err := h.svc.Reply(c.Context(), c.Params("id"), c.FormValue("status"), c.FormValue("reply"), dev); err != nil {
		return err
	}
	return h.page(c)
}
