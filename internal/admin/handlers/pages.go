package handlers

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/admin"
	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/admin/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// WithPages turns on the Pages panel (takedown of published pages). Without
// it the panel is not shown and its routes are not mounted.
func (h *Handler) WithPages(m admin.PageModerator) *Handler {
	h.pages = m
	return h
}

// mountPages adds the takedown routes under the owner gate.
func (h *Handler) mountPages(g fiber.Router) {
	if h.pages == nil {
		return
	}
	g.Post("/pages/disable", h.disablePages)
	g.Post("/pages/enable", h.enablePages)
}

// pagesPanel reads what is switched off now and fills in the account e-mails.
func (h *Handler) pagesPanel(ctx context.Context, msg string) (views.PagesData, error) {
	d := views.PagesData{Msg: msg}
	list, err := h.pages.Takedowns(ctx)
	if err != nil {
		return d, err
	}
	for i := range list {
		if list[i].Scope == model.TakedownAccount {
			list[i].Label = h.emailOf(ctx, list[i].Value)
		}
	}
	d.Items = list
	return d, nil
}

// emailOf finds the e-mail of an account id by listing users around it; an
// account the list no longer knows shows by its id.
func (h *Handler) emailOf(ctx context.Context, id string) string {
	users, err := h.svc.Users(ctx, "")
	if err == nil {
		for _, u := range users {
			if u.ID == id {
				return u.Email
			}
		}
	}
	return id
}

// target tells what the owner typed: an e-mail names an account, anything
// else is a page (a slug, or a whole page address whose last part is the slug).
func (h *Handler) target(ctx context.Context, raw string) (scope, value, label string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", errx.Validation("type a page address or an account e-mail")
	}
	if strings.Contains(raw, "@") {
		users, err := h.svc.Users(ctx, raw)
		if err != nil {
			return "", "", "", err
		}
		for _, u := range users {
			if strings.EqualFold(u.Email, raw) {
				return model.TakedownAccount, u.ID, u.Email, nil
			}
		}
		return "", "", "", errx.NotFound("no account with that e-mail")
	}
	if u, perr := url.Parse(raw); perr == nil && u.Path != "" && strings.Contains(raw, "/") {
		raw = u.Path
	}
	return model.TakedownPage, raw[strings.LastIndex(raw, "/")+1:], raw, nil
}

func (h *Handler) disablePages(c fiber.Ctx) error {
	ctx := c.Context()
	scope, value, label, err := h.target(ctx, c.FormValue("target"))
	if err != nil {
		return err
	}
	reason := strings.TrimSpace(c.FormValue("reason"))
	var msg string
	if scope == model.TakedownAccount {
		n, err := h.pages.DisableAccount(ctx, value, reason)
		if err != nil {
			return err
		}
		if n == 0 {
			msg = fmt.Sprintf("%s cannot publish pages now (it has none yet).", label)
		} else {
			msg = fmt.Sprintf("Switched off %d pages of %s; the account cannot publish new ones.", n, label)
		}
	} else {
		title, err := h.pages.DisablePage(ctx, value, reason)
		if err != nil {
			return err
		}
		msg = fmt.Sprintf("Switched off the page %q.", title)
	}
	logctx.L(ctx, h.log).Info("admin switched pages off", zap.String("scope", scope), zap.String("value", value), zap.String("reason", reason))
	return h.renderPages(c, msg)
}

func (h *Handler) enablePages(c fiber.Ctx) error {
	ctx := c.Context()
	value := c.FormValue("value")
	var msg string
	switch c.FormValue("scope") {
	case model.TakedownAccount:
		n, err := h.pages.EnableAccount(ctx, value)
		if err != nil {
			return err
		}
		if n == 0 {
			msg = "The account can publish pages again (no pages came back)."
		} else {
			msg = fmt.Sprintf("Switched on the account again; %d pages are back.", n)
		}
	case model.TakedownPage:
		if err := h.pages.EnablePage(ctx, value); err != nil {
			return err
		}
		msg = "Switched the page on again."
	default:
		return errx.Validation("unknown takedown kind")
	}
	logctx.L(ctx, h.log).Info("admin switched pages on", zap.String("scope", c.FormValue("scope")), zap.String("value", value))
	return h.renderPages(c, msg)
}

func (h *Handler) renderPages(c fiber.Ctx, msg string) error {
	d, err := h.pagesPanel(c.Context(), msg)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Type("html")
	return templ.Handler(views.PagesPanel(d)).Component.Render(c.Context(), c)
}
