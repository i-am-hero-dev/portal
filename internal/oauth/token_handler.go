// Package oauth — token_handler.go is the token endpoint.
package oauth

import (
	"errors"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/utc"
)

type tokenOut struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
}

// token serves both grants (HERO-266): authorization_code (first sign-in)
// and refresh_token (renewal, rotating the refresh token).
func (h *Handler) token(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	var (
		g   *apitoken.OAuthGrant
		err error
	)
	switch c.FormValue("grant_type") {
	case "authorization_code":
		g, err = h.svc.Exchange(c.Context(), c.FormValue("code"), c.FormValue("code_verifier"), c.FormValue("client_id"), c.FormValue("redirect_uri"))
	case "refresh_token":
		g, err = h.svc.Refresh(c.Context(), c.FormValue("refresh_token"), c.FormValue("client_id"))
	default:
		return c.Status(fiber.StatusBadRequest).JSON(oauthError{Error: "unsupported_grant_type"})
	}
	switch {
	case errors.Is(err, ErrInvalidGrant):
		return c.Status(fiber.StatusBadRequest).JSON(oauthError{Error: "invalid_grant", Description: "code or refresh token is wrong, used, revoked or expired, or PKCE does not match"})
	case errors.Is(err, ErrInvalidClient):
		return c.Status(fiber.StatusUnauthorized).JSON(oauthError{Error: "invalid_client"})
	case err != nil:
		return err
	}
	return c.JSON(tokenOut{
		AccessToken: g.Access, TokenType: "Bearer", Scope: "tasks:write",
		ExpiresIn: int64(g.AccessExpires.Sub(utc.Now()).Seconds()), RefreshToken: g.Refresh,
	})
}
