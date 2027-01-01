package github

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// CallbackPath is the "Setup URL" / callback GitHub sends the browser to
// after the App is installed or the person authorises it.
const CallbackPath = "/app/github/callback"

// VerificationJobs starts and reads asynchronous installation verification.
type VerificationJobs interface {
	Begin(ctx context.Context, installationID int64, code string) (string, error)
	Status(ctx context.Context, id string) (ghinstall.Verification, error)
}

// stateCookie binds the authorize round trip to the browser. Its value is
// "<nonce>.<installation id>": the nonce is also sent to GitHub as `state` and
// must come back equal. Without it an attacker could send a victim a callback
// URL with the attacker's own code and installation, and the victim's session
// would bind the attacker's installation to the victim's tenant.
const (
	stateCookie = "gh_install_state"
	stateMaxAge = 10 * 60 // seconds: the time to click through GitHub's page
)

// Callback handles the App's setup URL (HERO-116). It runs behind the
// session: the binding goes to the tenant the person is signed in to.
//
//   - a request that carries a code AND a state equal to this browser's
//     cookie is the return from the authorize step: bind the installation
//     named in the cookie;
//   - any other request with installation_id (fresh install, link opened by
//     hand or from the App settings; a code without our state is discarded,
//     it could be anybody's) sends the person to GitHub to authorise, with a
//     new random state, and comes back here with a code.
//
// installation_id is only a claim; Bind checks it against the person's
// installations on GitHub, requires them to own the account or administer the
// organisation, and refuses an installation bound to another tenant.
type Callback struct {
	jobs         VerificationJobs
	authorizeURL func(state string) string
	log          *zap.Logger
}

// NewCallback creates the handler.
func NewCallback(jobs VerificationJobs, authorizeURL func(state string) string, log *zap.Logger) *Callback {
	return &Callback{jobs: jobs, authorizeURL: authorizeURL, log: log.Named("github")}
}

// Register mounts the callback on a group that requires a session.
func (h *Callback) Register(r fiber.Router) { r.Get(CallbackPath, h.handle) }

func (h *Callback) handle(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Referrer-Policy", "no-referrer")
	// Binding an installation changes the tenant's integrations: not for the
	// shared demo tenant and not for an area-limited session (HERO-331).
	if demomode.Active(c.Context()) || areascope.From(c.Context()) != nil {
		return errx.Forbidden("this sign-in cannot connect a GitHub App installation")
	}
	if id := c.Query("verification"); id != "" {
		return h.status(c, id)
	}
	if code, state := c.Query("code"), c.Query("state"); code != "" && state != "" {
		if id, ok := takeState(c, state); ok {
			if h.jobs == nil {
				return ghinstall.ErrNotConfigured
			}
			job, err := h.jobs.Begin(c.Context(), id, code)
			if err != nil {
				return err
			}
			return c.Redirect().Status(fiber.StatusSeeOther).To(CallbackPath + "?verification=" + job)
		}
	}
	id, err := strconv.ParseInt(c.Query("installation_id"), 10, 64)
	if err != nil || id <= 0 {
		return errx.Validation("installation_id is missing; open the App install link from GitHub again")
	}
	if h.authorizeURL == nil || h.jobs == nil {
		return ghinstall.ErrNotConfigured
	}
	raw := make([]byte, 16)
	if _, err = rand.Read(raw); err != nil {
		return fmt.Errorf("github install state: %w", err)
	}
	nonce := hex.EncodeToString(raw)
	c.Cookie(&fiber.Cookie{
		Name: stateCookie, Value: nonce + "." + strconv.FormatInt(id, 10), Path: CallbackPath,
		HTTPOnly: true, SameSite: "Lax", Secure: authmw.SecureCookies(), MaxAge: stateMaxAge,
	})
	return c.Redirect().Status(fiber.StatusSeeOther).To(h.authorizeURL(nonce))
}

func (h *Callback) status(c fiber.Ctx, id string) error {
	if h.jobs == nil {
		return ghinstall.ErrNotConfigured
	}
	job, err := h.jobs.Status(c.Context(), id)
	poll := c.Get("HX-Request") == "true"
	if err != nil {
		if !poll || errx.HTTPStatus(err) != fiber.StatusNotFound {
			return err
		}
		job = ghinstall.Verification{State: "failed"}
	}
	if job.State == "bound" {
		if poll {
			c.Set("HX-Redirect", "/")
			return c.SendStatus(fiber.StatusNoContent)
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To("/")
	}

	state := installationStatusData{}
	switch {
	case job.Err != nil:
		state.Failure = job.Err.Error()
		if !poll {
			c.Status(errx.HTTPStatus(job.Err))
		}
	case job.State == "failed":
		state.Failure = "Verification did not succeed. Open the GitHub App installation again to retry."
		if !poll {
			c.Status(fiber.StatusForbidden)
		}
	default:
		state.PollURL = CallbackPath + "?verification=" + url.QueryEscape(id)
		state.Slow = job.Waiting >= time.Minute
		if !poll {
			c.Status(fiber.StatusAccepted)
		}
	}
	c.Type("html", "utf-8")
	if poll {
		return installationStatus(state).Render(c.Context(), c.Response().BodyWriter())
	}
	return installationPage(state).Render(c.Context(), c.Response().BodyWriter())
}

type installationStatusData struct {
	PollURL string
	Failure string
	Slow    bool
}

// takeState checks that state is the nonce in this browser's cookie, deletes
// the cookie (single use) and returns the installation id stored with it.
func takeState(c fiber.Ctx, state string) (int64, bool) {
	val := c.Cookies(stateCookie)
	c.Cookie(&fiber.Cookie{
		Name: stateCookie, Value: "", Path: CallbackPath, HTTPOnly: true, SameSite: "Lax",
		Secure: authmw.SecureCookies(), MaxAge: -1, Expires: utc.Now().Add(-time.Hour),
	})
	nonce, rawID, ok := strings.Cut(val, ".")
	if !ok || nonce == "" || subtle.ConstantTimeCompare([]byte(nonce), []byte(state)) != 1 {
		return 0, false
	}
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}
