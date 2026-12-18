package devicelogin

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/devicelogin/views"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/useragent"
)

// notOpenMsg is shown for a wrong, expired or already answered code. One
// message for all three, so the page does not tell a guesser which it was.
const notOpenMsg = "No sign-in is waiting for that code. Check the code on the other screen; a request ends after 2 minutes."

var lookupQuery = regexp.MustCompile(`^[0-9a-f]{32}$`)

// rememberApprove runs for a GET /approve before sign-in is checked: a
// signed-out phone that scanned the QR is sent to /login and, once signed
// in, back here (authmw.AfterLoginPath accepts exactly this path).
func (h *Handler) rememberApprove(c fiber.Ctx) error {
	if tenant.Get(c.Context()) == "" {
		if l := c.Query("l"); lookupQuery.MatchString(l) {
			authmw.SetAfterLogin(c, "/approve?l="+l)
		}
	}
	return c.Next()
}

// approvePage shows one request to approve (?l=<lookupID>, from the QR
// code) or, without l, the form to type the code.
func (h *Handler) approvePage(c fiber.Ctx) error {
	l := c.Query("l")
	if l == "" {
		return render(c, fiber.StatusOK, views.CodePage(views.CodeData{}))
	}
	r, err := h.Service.Pending(c.Context(), c.IP(), l)
	if errors.Is(err, ErrRateLimited) {
		return rateLimitedErr()
	}
	if errors.Is(err, ErrNotFound) {
		return render(c, fiber.StatusNotFound, views.CodePage(views.CodeData{Error: notOpenMsg}))
	}
	if err != nil {
		return err
	}
	data, err := h.approveData(c, r)
	if err != nil {
		return err
	}
	return render(c, fiber.StatusOK, views.ApprovePage(data))
}

// enterCode handles the typed code and moves to the approval page.
func (h *Handler) enterCode(c fiber.Ctx) error {
	if err := sameOrigin(c); err != nil {
		return err
	}
	id, err := h.Service.FindByCode(c.Context(), typist(c), c.FormValue("code"))
	switch {
	case errors.Is(err, ErrRateLimited):
		return render(c, fiber.StatusTooManyRequests, views.CodePage(views.CodeData{Error: "Too many tries. Wait a few minutes and try again."}))
	case errors.Is(err, ErrNotFound):
		return render(c, fiber.StatusUnprocessableEntity, views.CodePage(views.CodeData{Error: notOpenMsg}))
	case err != nil:
		return err
	}
	return c.Redirect().Status(fiber.StatusSeeOther).To("/approve?l=" + id)
}

// decide handles the approval form: Approve or Deny.
func (h *Handler) decide(c fiber.Ctx) error {
	if err := sameOrigin(c); err != nil {
		return err
	}
	userID := authmw.GetUserIDFromSession(c)
	l := c.FormValue("l")
	if c.FormValue("decision") == "deny" {
		r, err := h.Service.Deny(c.Context(), l, userID)
		if errors.Is(err, ErrNotFound) {
			return render(c, fiber.StatusNotFound, views.CodePage(views.CodeData{Error: notOpenMsg}))
		}
		if err != nil {
			return err
		}
		return render(c, fiber.StatusOK, views.DonePage(views.DoneData{Device: useragent.Label(r.UserAgent)}))
	}
	return h.approve(c, userID, l)
}

func (h *Handler) approve(c fiber.Ctx, userID, l string) error {
	known, err := h.Areas.Areas(c.Context())
	if err != nil {
		return err
	}
	days, _ := strconv.Atoi(c.FormValue("days"))
	g := &Grant{ApproverID: userID, AllAreas: c.FormValue("mode") != "only", KnownAreas: known, Days: days}
	if sc := areascope.From(c.Context()); sc != nil {
		g.ApproverAreas = sc.Areas
	}
	if info := usersession.InfoFrom(c.Context()); info != nil {
		g.ApproverExpires = info.ExpiresAt
	}
	if !g.AllAreas {
		for _, v := range c.Request().PostArgs().PeekMulti("areas") {
			g.Areas = append(g.Areas, string(v))
		}
	}
	r, err := h.Service.Approve(c.Context(), l, g)
	var de *errx.Error
	switch {
	case errors.Is(err, ErrNotFound):
		return render(c, fiber.StatusNotFound, views.CodePage(views.CodeData{Error: notOpenMsg}))
	case errors.As(err, &de) && (de.Kind() == errx.KindValidation || de.Kind() == errx.KindForbidden):
		return h.reshow(c, l, g, de)
	case err != nil:
		return err
	}
	scope := "all areas"
	if len(r.Areas) > 0 {
		scope = strings.Join(r.Areas, ", ")
	}
	return render(c, fiber.StatusOK, views.DonePage(views.DoneData{Approved: true, Device: useragent.Label(r.UserAgent), Scope: scope}))
}

// reshow draws the approval form again with the message and the choices made.
func (h *Handler) reshow(c fiber.Ctx, l string, g *Grant, cause *errx.Error) error {
	r, err := h.Service.Pending(c.Context(), c.IP(), l)
	if err != nil {
		return render(c, fiber.StatusNotFound, views.CodePage(views.CodeData{Error: notOpenMsg}))
	}
	data, err := h.approveData(c, r)
	if err != nil {
		return err
	}
	data.Error, data.Days, data.OnlyAreas, data.SelectedAreas = cause.Error(), g.Days, !g.AllAreas, map[string]bool{}
	for _, a := range g.Areas {
		data.SelectedAreas[a] = true
	}
	status := fiber.StatusUnprocessableEntity
	if cause.Kind() == errx.KindForbidden {
		status = fiber.StatusForbidden
	}
	return render(c, status, views.ApprovePage(data))
}

func (h *Handler) approveData(c fiber.Ctx, r *Request) (views.ApproveData, error) {
	areas, err := h.Areas.Areas(c.Context())
	if err != nil {
		return views.ApproveData{}, err
	}
	d := views.ApproveData{
		LookupID: r.LookupID, UserCode: FormatUserCode(r.UserCode), Device: useragent.Label(r.UserAgent),
		UserAgent: r.UserAgent, IP: r.IP, RequestedAt: r.CreatedAt.UTC().Format("2006-01-02 15:04:05"), Areas: areas,
	}
	if sc := areascope.From(c.Context()); sc != nil {
		// A limited approver can only hand out a subset of their own areas:
		// list just those, all ticked, so "only <their area>" is the default.
		d.LimitedTo, d.Areas, d.OnlyAreas = sc.Areas, sc.Areas, true
		d.SelectedAreas = map[string]bool{}
		for _, a := range sc.Areas {
			d.SelectedAreas[a] = true
		}
	}
	return d, nil
}

// sameOrigin refuses a form post that a browser says came from another
// site. The session cookie is SameSite=Lax (so a cross-site POST would not
// carry it anyway, as for the OAuth consent form); this is a second check
// with no token to manage. Old browsers that send no header pass.
func sameOrigin(c fiber.Ctx) error {
	if s := c.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return errx.Forbidden("this form must be sent from the site itself")
	}
	return nil
}
