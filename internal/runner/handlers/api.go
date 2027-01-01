// Package handlers serves the runner endpoints: pairing (public, the
// machine has no credentials yet), the runner API (runner token) and the
// Settings → Runners page (browser session).
package handlers

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/runner/service"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/tenant"
)

// Handler serves the runner endpoints.
type Handler struct {
	svc       runner.Service
	runs      runner.RunService
	gitOps    service.GitOperations
	gitTokens service.GitTokens
	// endpoints: model endpoints of projects, optional.
	endpoints   *service.Endpoints
	directFiles *runDirectFiles
	// leaseWait is how long an empty lease call is held (long poll).
	leaseWait time.Duration
	baseURL   string
	log       *zap.Logger
	// taskKeys: task states for the sweep, optional.
	taskKeys TaskKeys
	// prs: PR states of tasks for the sweep, optional.
	prs TaskPRStates
	// defaults: projects' run defaults, optional.
	defaults *service.RunDefaults
	// githubAccounts: see SetGitHubAccounts.
	githubAccounts func(ctx context.Context) ([]string, error)
	// logs: the output tail of runs, optional.
	logs      runner.RunLogService
	commands  *service.SessionCommands
	approvals *service.SessionApprovals
	events    SessionIngest
	reader    *service.SessionReader
	woken     WokenBy
	// secrets: run secrets sealed for the leasing runner, optional.
	secrets SecretSource
	// secretMark records runs that got secrets.
	secretMark SecretMarker
	// verifyTpls: the tenant's verify templates, optional.
	verifyTpls VerifyTemplates
	repair     RepairStarts // the start handshake of repair runs, optional
	// updates: newer runner releases for self-update; nil = none offered.
	updates *service.Updates
	// cliTeamID is the Apple Team ID reported by the CLI download offer.
	cliTeamID string
	// limitWarns: the weekly-limit warnings of the tenant's profiles, optional.
	limitWarns LimitWarner
	// tests: test jobs for the machines, optional.
	tests TestJobs
	rules RulesJobs
	// resolutions are the jobs of package remerge, nil without them.
	resolutions Resolutions
}

// SetUpdates turns on self-update offers in the hello reply.
func (h *Handler) SetUpdates(u *service.Updates) { h.updates = u }

// New creates the handler. baseURL is the public hub URL, for the approval
// link the CLI prints.
func New(svc runner.Service, baseURL string, log *zap.Logger) *Handler {
	return &Handler{svc: svc, baseURL: strings.TrimRight(baseURL, "/"), log: log, leaseWait: proto.LeaseWaitSeconds * time.Second}
}

// RegisterPublicRoutes registers pairing and the runner API. It must run
// before the session and API token middlewares: the runner sends its own
// bearer token, which the API token middleware would refuse.
func (h *Handler) RegisterPublicRoutes(app fiber.Router) {
	app.Post(proto.PathPair, h.pair)
	app.Post(proto.PathPairPoll, h.pairPoll)
	h.registerCLILatest(app)
	api := app.Group(strings.TrimSuffix(proto.APIPrefix, "/"), h.auth)
	api.Post("/hello", h.hello)
	h.registerRunAPI(api)
}

func (h *Handler) pair(c fiber.Ctx) error {
	var req proto.PairRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	st, err := h.svc.StartPairing(c.Context(), req.Name, req.Host, c.IP())
	if errors.Is(err, runner.ErrRateLimited) {
		return fiber.NewError(fiber.StatusTooManyRequests, err.Error())
	}
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(proto.PairResponse{
		Code: FormatCode(st.Code), Secret: st.Secret,
		URL:       h.baseURL + "/settings/runners", // no code in the link: the owner types it
		ExpiresIn: int(model.PairingTTL.Seconds()), Interval: 2,
	})
}

func (h *Handler) pairPoll(c fiber.Ctx) error {
	var req proto.PollRequest
	if err := c.Bind().JSON(&req); err != nil || req.Secret == "" {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	p, err := h.svc.PollPairing(c.Context(), req.Secret)
	if errors.Is(err, runner.ErrPairNotFound) {
		// Expired, unknown or already collected: the machine starts again.
		return fiber.NewError(fiber.StatusGone, "pairing expired")
	}
	if err != nil {
		return err
	}
	out := proto.PollResponse{State: p.State, Token: p.Token}
	if p.Runner != nil {
		out.RunnerID, out.Name = p.Runner.ID.Hex(), p.Runner.Name
	}
	return c.JSON(out)
}

type runnerCtxKey struct{}

// auth resolves the runner token and puts the runner's tenant and an actor
// into the context, so the run endpoints (step 3) work like any tenant route.
func (h *Handler) auth(c fiber.Ctx) error {
	header := c.Get(fiber.HeaderAuthorization)
	plain, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return runner.ErrInvalidToken
	}
	r, err := h.svc.Authenticate(c.Context(), strings.TrimSpace(plain))
	if err != nil {
		return err
	}
	ctx := tenant.Set(c.Context(), r.TenantID)
	if raw := c.Get(proto.LeaseHeader); raw != "" {
		epoch, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || epoch < 0 {
			return fiber.NewError(400, "invalid lease epoch")
		}
		ctx = proto.WithLeaseEpoch(ctx, epoch)
	}
	ctx = service.AsRunner(ctx, r)
	c.SetContext(context.WithValue(ctx, runnerCtxKey{}, r))
	err = c.Next()
	if errors.Is(err, runner.ErrStaleEpoch) {
		c.Set(proto.LeaseHeader, "stale")
		return c.Status(409).SendString("stale epoch")
	}
	return err
}

// FromContext returns the runner that authenticated the request.
func FromContext(ctx context.Context) *model.Runner {
	r, _ := ctx.Value(runnerCtxKey{}).(*model.Runner)
	return r
}

func (h *Handler) hello(c fiber.Ctx) error {
	r := FromContext(c.Context())
	var st model.Status
	if err := c.Bind().JSON(&st); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.svc.Hello(c.Context(), r, &st); err != nil {
		return err
	}
	rm, err := h.svc.TakeRemove(c.Context(), r)
	if err != nil {
		return err
	}
	// The request is handed over on every hello until the runner answers it
	// (Hello clears r.SetDefault when the answer came with this hello).
	closed, prs, merged := h.folderStates(c.Context(), st.Folders)
	return c.JSON(proto.HelloResponse{RunnerID: r.ID.Hex(), Name: r.Name, Protocol: model.ProtocolVersion, Remove: rm, SetDefault: r.SetDefault, Closed: closed, PRs: prs, Merged: merged, EndedReviews: h.endedReviews(c.Context(), st.ReviewTrees),
		Update: h.updates.For(c.Context(), st.Platform, st.Version), DirectUploads: h.directFiles != nil})
}

// FormatCode shows a code as XXXX-XXXX.
func FormatCode(code string) string {
	if len(code) != 8 {
		return code
	}
	return code[:4] + "-" + code[4:]
}
