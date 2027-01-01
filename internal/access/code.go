package access

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/access/views"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/hookpair"
	"iamhero.dev/internal/runner"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Lines shown inside the code card.
const (
	msgNotFound    = "No browser, computer or runner is waiting with this code. Check the code on the other screen; a request ends after 2 to 10 minutes."
	msgRateLimited = "Too many tries. Wait a few minutes."
	msgDecided     = "This code was already approved or denied."
	msgFailed      = "Could not check the code. Try again."
	msgShort       = "A code has 8 characters."
)

// Lookup budget: one signed-in person may look up this many codes per
// window, however many flows each lookup asks. It replaces the browser
// flow's 5-tries-per-person count for this page (a typo or a computer's code
// must not lock browser codes out); each flow still limits its own decisions.
const (
	lookupLimit  = 20
	lookupWindow = 10 * time.Minute
)

// code answers GET /settings/access/code?code=: it asks every flow that has
// codes whether it knows this one and draws the confirm card of each that
// does (normally one). Nothing is changed by a lookup.
func (h *Handler) code(c fiber.Ctx) error {
	d, err := h.lookup(c, c.Query("code"))
	if err != nil {
		return err
	}
	return render(c, views.CodePanel(d))
}

// lookup tries the typed code against the browser sign-ins and, for a full
// sign-in, the computer and runner pairings. An area-limited sign-in may
// only approve browsers (it cannot mint a computer token or pair a runner:
// those pages are blocked for it), so the other two stores are not asked.
func (h *Handler) lookup(c fiber.Ctx, typed string) (views.CodeData, error) {
	d := views.CodeData{Code: typed, Focus: true}
	if strings.TrimSpace(typed) == "" {
		return d, nil
	}
	// A code of the wrong length cannot be anybody's: say so before any
	// limiter or store is touched, so a half-typed code costs no try.
	norm, ok := devicelogin.NormalizeUserCode(typed)
	if !ok {
		d.Error = msgShort
		return d, nil
	}
	allowed, err := h.cfg.Limiter.Allow(c.Context(), "access:code:"+actor.OwnerOr(c.Context(), tenant.Get(c.Context())), lookupLimit, lookupWindow)
	if err != nil {
		return d, fmt.Errorf("access lookup limit: %w", err)
	}
	if !allowed {
		d.Error = msgRateLimited
		return d, nil
	}
	d.Shown = norm
	var limited, decided bool
	card, err := h.cfg.Browsers.ConfirmCard(c, typed)
	switch {
	case err == nil:
		d.Cards = append(d.Cards, card)
	case errors.Is(err, devicelogin.ErrRateLimited):
		limited = true
	case !errors.Is(err, devicelogin.ErrNotFound):
		return d, err
	}
	if areascope.From(c.Context()) == nil {
		for _, f := range []struct {
			kind string
			p    Pairer
		}{{views.KindComputer, h.cfg.Computers}, {views.KindRunner, h.cfg.Runners}} {
			p, err := f.p.Pending(c.Context(), typed)
			switch {
			case err == nil:
				d.Pairs = append(d.Pairs, views.Pair{Kind: f.kind, Pairing: p})
			case errors.Is(err, runner.ErrPairDecided):
				decided = true
			case errors.Is(err, runner.ErrRateLimited), errors.Is(err, hookpair.ErrRateLimited):
				limited = true
			case !errors.Is(err, runner.ErrPairNotFound):
				return d, err
			}
		}
	}
	if len(d.Cards)+len(d.Pairs) > 0 {
		return d, nil
	}
	switch {
	case limited:
		d.Error = msgRateLimited
	case decided:
		d.Error = msgDecided
	default:
		d.Error = msgNotFound
	}
	return d, nil
}

// decide answers POST /settings/access/decide: Approve or Deny of a computer
// or runner pairing (browsers have their own form, POST /approve). A full
// sign-in only: the same wall as the pages these pairings used to live on.
func (h *Handler) decide(c fiber.Ctx) error {
	kind := c.FormValue("kind")
	var p Pairer
	switch kind {
	case views.KindComputer:
		p = h.cfg.Computers
	case views.KindRunner:
		p = h.cfg.Runners
	default:
		return errx.Validation("kind must be computer or runner")
	}
	if areascope.From(c.Context()) != nil {
		return errx.Forbidden("a limited sign-in cannot connect computers or runners")
	}
	approve := c.FormValue("approve") == "true"
	d := views.CodeData{Focus: true}
	if err := p.Decide(c.Context(), c.FormValue("code"), approve); err != nil {
		d.Error = decideError(err)
		if runner.PlanRefusal(err) != "" {
			d.Code = devicelogin.FormatUserCode(c.FormValue("code")) // still valid: approve it again after a revoke
		}
	} else {
		d.Notice = decidedNotice(kind, approve)
	}
	return render(c, views.CodePanel(d))
}

// decidedNotice says what the answer did, per flow.
func decidedNotice(kind string, approve bool) string {
	switch {
	case !approve:
		return "Denied. The machine was told no."
	case kind == views.KindRunner:
		return "Approved. The runner finishes pairing within a few seconds."
	}
	return "Approved. The computer collects its token within a few seconds."
}

// decideError is the line for a failed answer. A refusal the person can act
// on (a plan limit) is spelled out; anything else is left to the log.
func decideError(err error) string {
	var de *errx.Error
	switch {
	case errors.Is(err, runner.ErrPairNotFound):
		return msgNotFound
	case errors.Is(err, runner.ErrPairDecided):
		return msgDecided
	case errors.Is(err, runner.ErrRateLimited), errors.Is(err, hookpair.ErrRateLimited):
		return msgRateLimited
	case runner.PlanRefusal(err) != "":
		return runner.PlanRefusal(err)
	case errors.As(err, &de) && de.Kind() == errx.KindValidation:
		return de.Error()
	}
	return msgFailed
}
