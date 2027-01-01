package usersession

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/useragent"
)

// SessionKeyRowID is the Redis-session key holding the record handle.
const SessionKeyRowID = "sessionRowID"

// BeginInput describes a sign-in that succeeded and needs a session.
type BeginInput struct {
	UserID, Email, DisplayName, AvatarURL string
	// Method is google, github, apple, magic, device or dev.
	Method string
	// Areas limits the session to these areas; nil means all.
	Areas []string
	// Lifetime is the hard expiry; 0 means DefaultLifetime. A non-zero
	// Lifetime also sets the Redis idle timeout to match, so a 7-day
	// session is not dropped after one idle day.
	Lifetime time.Duration
}

// Begin starts the session for the current request: it gives the browser a
// fresh session id (so an id planted before sign-in is useless), fills in
// the identity keys and writes the record the guard checks on every request.
func (s *Service) Begin(c fiber.Ctx, in BeginInput) error {
	sess := session.FromContext(c)
	if sess == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "session not available")
	}
	rec, err := s.Register(c.Context(), Registration{
		UserID: in.UserID, Label: useragent.Label(c.Get(fiber.HeaderUserAgent)), IP: c.IP(),
		Method: in.Method, Areas: in.Areas, Lifetime: in.Lifetime,
	})
	if err != nil {
		return err
	}
	if err := sess.Regenerate(); err != nil {
		return errx.Internal("could not start the session").Wrap(err)
	}
	if in.Lifetime > 0 {
		sess.Session.SetIdleTimeout(in.Lifetime)
	}
	sess.Set(authmw.SessionKeyUserID, in.UserID)
	sess.Set(authmw.SessionKeyTenantID, in.UserID)
	sess.Set(authmw.SessionKeyEmail, in.Email)
	sess.Set(authmw.SessionKeyDisplayName, in.DisplayName)
	sess.Set(authmw.SessionKeyAvatarURL, in.AvatarURL)
	sess.Set(SessionKeyRowID, rec.ID)
	return nil
}
