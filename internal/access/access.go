// Package access serves the Access page (/settings/access): one page of
// cards for everything that can get into the account. It holds no state of
// its own: it reads the lists (browsers, tokens) and hands a typed code to
// the three flows that know codes (browser sign-in, `iamhero login`,
// `iamhero connect`), each with its own rate limits.
package access

import (
	"context"
	"errors"
	"time"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/usersession"
)

// Sessions lists the signed-in browsers (usersession.Service).
type Sessions interface {
	List(ctx context.Context) ([]*usersession.Session, error)
}

// Tokens lists the active API tokens (apitoken.Service).
type Tokens interface {
	List(ctx context.Context) ([]*tokenmodel.Token, error)
}

// Pairer is a flow that pairs a machine by a typed code: looking the code up
// and answering it. The hook login and the runner pairing both fit.
type Pairer interface {
	Pending(ctx context.Context, code string) (*rmodel.Pairing, error)
	Decide(ctx context.Context, code string, approve bool) error
}

// Browsers is the browser sign-in flow (devicelogin.Handler): a typed code
// becomes the confirm card of the browser behind it.
type Browsers interface {
	ConfirmCard(c fiber.Ctx, typed string) (templ.Component, error)
}

// Limiter counts events per key in a window (devicelogin.Limiter).
type Limiter interface {
	Allow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error)
}

// Config holds what the handler needs; Validate checks it.
type Config struct {
	Sessions  Sessions
	Tokens    Tokens
	Browsers  Browsers
	Computers Pairer
	Runners   Pairer
	// Limiter holds the signed-in person's budget of code lookups.
	Limiter Limiter
}

// Validate reports a missing dependency.
func (c Config) Validate() error {
	switch {
	case c.Sessions == nil:
		return errors.New("access: Sessions is required")
	case c.Tokens == nil:
		return errors.New("access: Tokens is required")
	case c.Browsers == nil:
		return errors.New("access: Browsers is required")
	case c.Computers == nil:
		return errors.New("access: Computers is required")
	case c.Runners == nil:
		return errors.New("access: Runners is required")
	case c.Limiter == nil:
		return errors.New("access: Limiter is required")
	}
	return nil
}

// Handler serves the Access page and its code card.
type Handler struct {
	cfg Config
}

// New validates cfg and creates the handler.
func New(cfg Config) (*Handler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Handler{cfg: cfg}, nil
}

// RegisterRoutes registers the routes on the protected (session) group.
// They are outside the API token paths, so a token cannot approve a code.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/settings/access", h.page)
	r.Get("/settings/access/lists", h.lists)
	r.Get("/settings/access/code", h.code)
	r.Post("/settings/access/decide", h.decide)
	// The browsers list used to be its own page; it is a card now.
	r.Get("/settings/browsers", func(c fiber.Ctx) error {
		return c.Redirect().Status(fiber.StatusFound).To("/settings/access")
	})
}

func render(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}
