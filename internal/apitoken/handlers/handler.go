// Package handlers exposes api token management (session only) and the
// bearer-token middleware.
package handlers

import (
	"context"
	"errors"
	"fmt"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/views"
	"iamhero.dev/pkg/errx"
)

// Handler serves the token settings page and its JSON API. These routes are
// outside TokenAllowedPath, so only a browser session can manage tokens.
type Handler struct {
	svc   apitoken.Service
	areas AreaLister
	log   *zap.Logger
	// members and memberNames: see SetMembers.
	members     apitoken.MemberKeys
	memberNames func(ctx context.Context) (map[string]string, error)
}

// AreaLister returns the area names in use, for the "limit to areas" choice.
type AreaLister interface {
	Areas(ctx context.Context) ([]string, error)
}

// New creates the handler.
func New(svc apitoken.Service, areas AreaLister, log *zap.Logger) *Handler {
	return &Handler{svc: svc, areas: areas, log: log}
}

// RegisterRoutes registers routes on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/settings/tokens", h.page)
	r.Post("/settings/tokens", h.createForm)
	r.Post("/settings/tokens/revoke-stale", h.revokeStaleForm)
	r.Delete("/settings/tokens/members/:id", h.revokeMemberForm)
	r.Delete("/settings/tokens/:id", h.revokeForm)
	r.Get("/api/tokens", h.listJSON)
	r.Post("/api/tokens", h.createJSON)
	r.Delete("/api/tokens/:id", h.revokeJSON)
}

// CreateTokenRequest is the JSON body of POST /api/tokens.
type CreateTokenRequest struct {
	Name      string   `json:"name"`
	Scopes    []string `json:"scopes"`
	Role      string   `json:"role"` // in place of scopes
	ActorType string   `json:"actorType"`
	// Areas limits the token to these project areas; empty = all.
	Areas []string `json:"areas"`
}

// TokenListResponse lists tokens (never the secret).
type TokenListResponse struct {
	Data []*model.Token `json:"data"`
}

// CreatedTokenResponse returns the new token and, once, its plain value.
type CreatedTokenResponse struct {
	Data  *model.Token `json:"data"`
	Token string       `json:"token"`
}

func render(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}

// load fills data with the lists. Revoked tokens are read from the database
// only when showRevoked is set; otherwise only their count is (HERO-245).
func (h *Handler) load(c fiber.Ctx, data *views.TokensPageData, showRevoked bool) error {
	all, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	// Computer tokens (iamhero login) are listed on the Access page.
	data.Tokens = make([]*model.Token, 0, len(all))
	for _, t := range all {
		if t.Purpose != apitoken.PurposeComputer {
			data.Tokens = append(data.Tokens, t)
		}
	}
	if data.RevokedCount, err = h.svc.CountRevoked(c.Context()); err != nil {
		return err
	}
	if showRevoked {
		data.ShowRevoked = true
		if data.Revoked, err = h.svc.ListRevoked(c.Context()); err != nil {
			return err
		}
	}
	if err = h.loadMembers(c.Context(), data); err != nil {
		return err
	}
	data.Areas, err = h.areas.Areas(c.Context())
	return err
}

// panel re-renders the swappable part after create or revoke; the list goes
// back to its default (revoked hidden).
func (h *Handler) panel(c fiber.Ctx, data *views.TokensPageData) error {
	if err := h.load(c, data, false); err != nil {
		return err
	}
	return render(c, views.TokensPanel(*data))
}

// showRevoked validates ?revoked: absent or "0" hides, "1" shows, anything
// else is a 422 (the value only selects a query, never reaches the database).
func showRevoked(c fiber.Ctx) (bool, error) {
	switch c.Query("revoked") {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, errx.Validation("revoked must be 1 or omitted")
}

func (h *Handler) page(c fiber.Ctx) error {
	show, err := showRevoked(c)
	if err != nil {
		return err
	}
	var data views.TokensPageData
	if err := h.load(c, &data, show); err != nil {
		return err
	}
	return render(c, views.TokensPage(data))
}

func (h *Handler) createForm(c fiber.Ctx) error {
	args := c.Request().PostArgs()
	scopes := make([]string, 0, 2)
	for _, v := range args.PeekMulti("scopes") {
		scopes = append(scopes, string(v))
	}
	// A role brings its own scopes; the ticks of the hidden list say nothing then.
	role := c.FormValue("role")
	if role != "" {
		scopes = nil
	}
	// areaMode=all ignores ticked areas, so the radio is the source of truth;
	// "only" with nothing ticked is an error, not a silent "all".
	var areas []string
	if c.FormValue("areaMode") == "only" {
		for _, v := range args.PeekMulti("areas") {
			areas = append(areas, string(v))
		}
		if len(areas) == 0 {
			return errx.Validation("pick at least one area, or choose all areas")
		}
	}
	_, plain, err := h.svc.Create(c.Context(), &apitoken.CreateInput{
		Name: c.FormValue("name"), Role: role, Scopes: scopes, ActorType: c.FormValue("actorType"), Areas: areas,
	})
	if err != nil {
		// A 422 leaves the form as it was typed; app.js shows the message on it.
		return err
	}
	return h.panel(c, &views.TokensPageData{NewToken: plain})
}

func (h *Handler) revokeForm(c fiber.Ctx) error {
	var data views.TokensPageData
	err := h.svc.Revoke(c.Context(), c.Params("id"))
	switch {
	case errors.Is(err, apitoken.ErrAlreadyRevoked):
		// Revoked in another tab: the fresh list drops the row.
		data.Notice = "That token was already revoked. The list is up to date now."
	case err != nil:
		return err
	}
	return h.panel(c, &data)
}

// revokeStaleForm is the one-click clean-up of unused tokens (HERO-266).
func (h *Handler) revokeStaleForm(c fiber.Ctx) error {
	n, err := h.svc.RevokeStale(c.Context())
	if err != nil {
		return err
	}
	return h.panel(c, &views.TokensPageData{Notice: fmt.Sprintf("%d unused token(s) revoked", n)})
}

func (h *Handler) listJSON(c fiber.Ctx) error {
	show, err := showRevoked(c)
	if err != nil {
		return err
	}
	tokens, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	if show {
		rev, err := h.svc.ListRevoked(c.Context())
		if err != nil {
			return err
		}
		tokens = append(tokens, rev...)
	}
	return c.JSON(TokenListResponse{Data: tokens})
}

func (h *Handler) createJSON(c fiber.Ctx) error {
	var req CreateTokenRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	t, plain, err := h.svc.Create(c.Context(), &apitoken.CreateInput{Name: req.Name, Role: req.Role, Scopes: req.Scopes, ActorType: req.ActorType, Areas: req.Areas})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(CreatedTokenResponse{Data: t, Token: plain})
}

func (h *Handler) revokeJSON(c fiber.Ctx) error {
	if err := h.svc.Revoke(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
