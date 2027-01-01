// Package handlers serves `iamhero login`: the public start/poll endpoints
// the machine calls, and the connect page (/settings/hook-login, reached from Access) where the signed-in
// owner approves the code.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/hookpair"
	"iamhero.dev/internal/hookpair/proto"
	"iamhero.dev/internal/hookpair/service"
	"iamhero.dev/internal/hookpair/views"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/runner"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// Pairer is what the handlers need from the service.
type Pairer interface {
	Start(ctx context.Context, name, host, ip, runnerName string) (*hookpair.Started, error)
	Poll(ctx context.Context, secret string) (*hookpair.Poll, error)
	Pending(ctx context.Context, code string) (*rmodel.Pairing, error)
	Decide(ctx context.Context, code string, approve bool) error
}

// ComputerTokens is what revoking a computer needs from apitoken.Service:
// the user's tokens (filtered here to the ones `iamhero login` minted) and
// revoking one.
type ComputerTokens interface {
	List(ctx context.Context) ([]*tokenmodel.Token, error)
	Revoke(ctx context.Context, id string) error
}

// Handler serves the login endpoints and page.
type Handler struct {
	svc       Pairer
	computers ComputerTokens
	baseURL   string
}

// New creates the handler. baseURL is the public hub URL, for the approval
// link the CLI prints.
func New(svc Pairer, computers ComputerTokens, baseURL string) *Handler {
	return &Handler{svc: svc, computers: computers, baseURL: strings.TrimRight(baseURL, "/")}
}

// Pairing is the pairing service, for the Access page: it looks a typed code
// up and decides it with the same limits as this page.
func (h *Handler) Pairing() Pairer { return h.svc }

// RegisterPublicRoutes registers start and poll. It must run before the
// session and API token middlewares: the machine has no credentials yet.
func (h *Handler) RegisterPublicRoutes(app fiber.Router) {
	app.Post(proto.PathStart, h.start)
	app.Post(proto.PathPoll, h.poll)
}

// RegisterProtectedRoutes registers the approval page on the session group.
// /settings/ is outside the API token paths, so an API token cannot approve
// a login.
func (h *Handler) RegisterProtectedRoutes(r fiber.Router) {
	r.Get(proto.ApprovePath, h.page)
	r.Get(proto.ApprovePath+"/code", h.code)
	r.Post(proto.ApprovePath+"/decide", h.decide)
	r.Delete(proto.ApprovePath+"/tokens/:id", h.revoke)
}

func (h *Handler) start(c fiber.Ctx) error {
	var req proto.StartRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	st, err := h.svc.Start(c.Context(), req.Name, req.Host, c.IP(), req.RunnerName)
	if errors.Is(err, hookpair.ErrRateLimited) {
		return fiber.NewError(fiber.StatusTooManyRequests, err.Error())
	}
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(proto.StartResponse{
		Code: formatCode(st.Code), Secret: st.Secret,
		// No code in the link: the owner types it, so approving is always
		// a deliberate act with the machine in front of them.
		URL:       h.baseURL + proto.ApprovePath,
		ExpiresIn: int(rmodel.PairingTTL.Seconds()), Interval: 2,
	})
}

func (h *Handler) poll(c fiber.Ctx) error {
	var req proto.PollRequest
	if err := c.Bind().JSON(&req); err != nil || req.Secret == "" {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	p, err := h.svc.Poll(c.Context(), req.Secret)
	if errors.Is(err, runner.ErrPairNotFound) {
		// Expired, unknown or already collected: the machine starts again.
		return fiber.NewError(fiber.StatusGone, "login expired")
	}
	if err != nil {
		return err
	}
	return c.JSON(proto.PollResponse{
		State: p.State, Token: p.Token,
		RunnerToken: p.RunnerToken, RunnerID: p.RunnerID, RunnerName: p.RunnerName, RunnerError: p.RunnerError,
	})
}

func (h *Handler) page(c fiber.Ctx) error {
	// A ?code= in the link is ignored on purpose: the owner types the code
	// the machine shows (see the runner pairing page).
	return render(c, views.HookLoginPage(views.PageData{}))
}

// computerTokens lists the active tokens `iamhero login` minted. Tokens made
// before the purpose was recorded have none and stay on the API tokens page.
func (h *Handler) computerTokens(ctx context.Context) ([]*tokenmodel.Token, error) {
	all, err := h.computers.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list computer tokens: %w", err)
	}
	out := make([]*tokenmodel.Token, 0, len(all))
	for _, t := range all {
		if t.Purpose == apitoken.PurposeComputer {
			out = append(out, t)
		}
	}
	return out, nil
}

// revoke takes one computer's token away. The list it is revoked from is the
// Computers card on the Access page, so the answer sends the browser back
// there (HX-Redirect) and the card, with its count, is drawn fresh. Only a
// computer token can be revoked here: any other id is a 404, so this route
// is not a second way to the API tokens page.
func (h *Handler) revoke(c fiber.Ctx) error {
	id := c.Params("id")
	rows, err := h.computerTokens(c.Context())
	if err != nil {
		return err
	}
	found := false
	for _, t := range rows {
		found = found || t.ID.Hex() == id
	}
	if !found {
		return errx.NotFound("no such computer")
	}
	if err = h.computers.Revoke(c.Context(), id); err != nil {
		return err
	}
	// The lists read themselves again; the rest of the page stays.
	c.Set("HX-Trigger", live.EventSettingsList+"-"+live.ListTokens)
	return c.SendStatus(fiber.StatusOK)
}

func (h *Handler) code(c fiber.Ctx) error {
	code := c.Query("code")
	p, err := h.svc.Pending(c.Context(), code)
	if err != nil {
		return render(c, views.HookLoginPanel(views.PageData{Code: code, Error: pairError(err)}))
	}
	return render(c, views.HookLoginPanel(views.PageData{Pending: p, PendingCode: formatCode(p.Code)}))
}

func (h *Handler) decide(c fiber.Ctx) error {
	approve := c.FormValue("approve") == "true"
	d := views.PageData{Notice: "Denied. The machine was told no."}
	if approve {
		d.Notice = "Approved. The machine collects its token within a few seconds."
	}
	if err := h.svc.Decide(c.Context(), service.NormalizeCode(c.FormValue("code")), approve); err != nil {
		d = views.PageData{Error: pairError(err)}
	}
	return render(c, views.HookLoginPanel(d))
}

func render(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}

// pairError is the line shown for a failed lookup or decision. Other errors
// are not spelled out on the page; they are logged by the error handler.
func pairError(err error) string {
	switch {
	case errors.Is(err, runner.ErrPairNotFound):
		return "No machine is waiting with this code. Codes last 10 minutes: run iamhero login again."
	case errors.Is(err, runner.ErrPairDecided):
		return "This code was already approved or denied."
	case errors.Is(err, hookpair.ErrRateLimited):
		return "Too many tries. Wait a few minutes."
	}
	return "Could not check the code. Try again."
}

// formatCode shows the 8-character code as XXXX-XXXX.
func formatCode(code string) string {
	if len(code) != 8 {
		return code
	}
	return code[:4] + "-" + code[4:]
}
