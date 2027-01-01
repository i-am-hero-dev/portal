package demo

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	authmodel "iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/logctx"
)

// SessionStarter creates the session record and the browser session
// (usersession.Service). It is the same call every sign-in method uses, so a
// demo session is revocable, expires and shows up in the guard like any other.
type SessionStarter interface {
	Begin(c fiber.Ctx, in usersession.BeginInput) error
}

// Users looks the demo user up; it is how the handler learns that the seed
// has run (auth.AuthService satisfies it).
type Users interface {
	GetCurrentUser(ctx context.Context, userID string) (*authmodel.User, error)
}

// startLimit caps new demo sessions per client address. "Try the demo" is
// public and each click writes a session record and a Redis session; the cap
// stops a script from filling both. A household or an office sharing one
// address still gets 60 an hour.
const (
	startLimit  = 60
	startWindow = time.Hour
)

// Handler serves POST /demo.
type Handler struct {
	sessions SessionStarter
	users    Users
	limiter  entitlements.RateLimiter
	log      *zap.Logger
	qa       Tenants // set only in a throwaway app, see EnableQA
	commit   string
}

// NewHandler creates the handler; every argument is required.
func NewHandler(sessions SessionStarter, users Users, limiter entitlements.RateLimiter, log *zap.Logger) *Handler {
	return &Handler{sessions: sessions, users: users, limiter: limiter, log: log}
}

// RegisterRoutes mounts the public route. Register it after the session
// middleware: Begin needs the Redis session.
func (h *Handler) RegisterRoutes(app fiber.Router) {
	app.Post("/demo", h.start)
	if h.qa != nil {
		app.Get("/qa/identity", h.identity)
	}
}

// start signs the visitor in as the shared demo user and sends them to
// /today. A visitor who is already signed in as themselves is not switched
// to the demo (it would silently sign them out of their own account).
func (h *Handler) start(c fiber.Ctx) error {
	account, err := h.account(c)
	if err != nil {
		return err
	}
	if id := authmw.GetUserIDFromSession(c); id != "" && id != demomode.UserID && id != demomode.MemberID {
		return c.Redirect().Status(fiber.StatusSeeOther).To("/today")
	}
	ctx := c.Context()
	ok, wait, err := h.limiter.Allow(ctx, "demo:start:"+c.IP(), startLimit, startWindow)
	if err != nil {
		// A limiter outage must not close the front door; log and go on.
		logctx.L(ctx, h.log).Warn("demo start: rate limiter unavailable, allowing", zap.Error(err))
	} else if !ok {
		// The real wait, as the other limiters send it (HERO-259 review).
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		logctx.L(ctx, h.log).Info("demo start refused: too many sessions from one address", zap.Duration("wait", wait))
		return fiber.NewError(fiber.StatusTooManyRequests, "too many demo sessions from this address, try again later")
	}
	user, err := h.users.GetCurrentUser(ctx, account)
	if err != nil || user == nil {
		// The seed migration has not run on this environment yet.
		logctx.L(ctx, h.log).Error("demo start: demo user missing (run the seed migrations)", zap.Error(err))
		return fiber.NewError(fiber.StatusServiceUnavailable, "the demo is not ready yet, try again in a minute")
	}
	if err := h.sessions.Begin(c, usersession.BeginInput{
		UserID: user.IDHex(), Email: user.Email, DisplayName: user.DisplayName, AvatarURL: user.AvatarURL,
		Method: demomode.Method, Lifetime: demomode.SessionLifetime,
	}); err != nil {
		return err
	}
	if err := h.enterTenant(c, account); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/today")
}

// VisitorKey names the visitor behind a request for the rate limiter
// (entitlements.WithVisitorKey). Every visitor of the demo is the same user,
// so counting by user would give one shared budget: one noisy visitor would
// lock the others out. A demo session counts by its own session record id;
// any other request returns "" and is counted as before.
func VisitorKey(ctx context.Context) string {
	if info := usersession.InfoFrom(ctx); info != nil && info.Demo {
		return info.RowID
	}
	return ""
}
