package handlers

import (
	"context"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
)

// registerDeliveryAPI adds branch delivery to the runner-token group
// (HERO-170). Every call names the runner's own run and one of its repos.
func (h *Handler) registerDeliveryAPI(api fiber.Router) {
	api.Post("/runs/:id/push-token", h.pushToken)
	api.Post("/runs/:id/pull-token", h.pullToken)
	api.Post("/runs/:id/open-pr", h.openPR)
	api.Post("/runs/:id/delivery", h.delivery)
	api.Post("/repo-access", h.repoAccess)
	api.Post("/runs/:id/handover", h.handover)
	api.Post("/runs/:id/files", h.attachFile)
	api.Post("/runs/:id/review", h.review)
	api.Post("/runs/:id/epic-qa", h.qaResult)
	api.Post("/runs/:id/past-points", h.pastPoints)
	api.Post("/runs/:id/shots", h.attachShot)
	if h.directFiles != nil {
		api.Post("/runs/:id/files/prepare", func(c fiber.Ctx) error { return h.prepareRunFile(c, false) })
		api.Post("/runs/:id/shots/prepare", func(c fiber.Ctx) error { return h.prepareRunFile(c, true) })
	}
}

// attachShot takes one browser-check screenshot (raw PNG, ?name=) of an
// auto run (HERO-303).
func (h *Handler) attachShot(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	if err := h.runs.AttachShot(c.Context(), FromContext(c.Context()), c.Params("id"), c.Query("name"), c.Body()); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusCreated)
}

// attachFile takes one result file (raw body, ?name=) of a scratch auto run.
func (h *Handler) attachFile(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	if err := h.runs.AttachFile(c.Context(), FromContext(c.Context()), c.Params("id"), c.Query("name"), c.Body()); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusCreated)
}

func (h *Handler) handover(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var req proto.Handover
	if len(c.Body()) > 0 {
		if err := c.Bind().JSON(&req); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
		}
	}
	if err := h.runs.Handover(c.Context(), FromContext(c.Context()), c.Params("id"), req.NoCommits); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *Handler) repoAccess(c fiber.Ctx) error {
	if h.runs == nil {
		return c.JSON(proto.RepoAccess{Reason: "runs are not enabled on this hub"})
	}
	var req proto.RepoRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if handled, err := h.gitOperation(c, &service.GitOperation{Kind: service.GitAccess, Repo: req.Repo}); handled {
		return err
	}
	ok, why := h.runs.AppAccess(c.Context(), FromContext(c.Context()), req.Repo)
	return c.JSON(proto.RepoAccess{App: ok, Reason: why})
}

func (h *Handler) pushToken(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	return h.repoToken(c, service.GitPush, h.runs.PushToken)
}

// pullToken: a read-only token, for mirror fetches (HERO-213).
func (h *Handler) pullToken(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	return h.repoToken(c, service.GitPull, h.runs.PullToken)
}

func (h *Handler) repoToken(c fiber.Ctx, kind string, mint func(context.Context, *model.Runner, string, string) (string, time.Time, error)) error {
	var req proto.RepoRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if handled, err := h.gitOperation(c, &service.GitOperation{Kind: kind, RunID: c.Params("id"), Repo: req.Repo}); handled {
		return err
	}
	tok, exp, err := mint(c.Context(), FromContext(c.Context()), c.Params("id"), req.Repo)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(proto.PushToken{Token: tok, ExpiresAt: exp.UTC().Format(time.RFC3339)})
}

func (h *Handler) openPR(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var req proto.OpenPRRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if handled, err := h.gitOperation(c, &service.GitOperation{Kind: service.GitPR, RunID: c.Params("id"), Repo: req.Repo, Head: req.Head, Base: req.Base}); handled {
		return err
	}
	d, err := h.runs.OpenPR(c.Context(), FromContext(c.Context()), c.Params("id"), req.Repo, req.Head, req.Base)
	if err != nil {
		return err
	}
	return c.JSON(proto.Delivery{Repo: d.Repo, Branch: d.Branch, By: d.By, PRURL: d.PRURL, PRNumber: d.PRNumber})
}

func (h *Handler) delivery(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var req proto.Delivery
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	d := &model.Delivery{Repo: req.Repo, Branch: req.Branch, By: req.By, PRURL: req.PRURL, PRNumber: req.PRNumber, NeedsPR: req.NeedsPR}
	if err := h.runs.Deliver(c.Context(), FromContext(c.Context()), c.Params("id"), d); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// review posts the runner's review of a check@v1 run on its task.
func (h *Handler) review(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var in proto.RunReview
	if err := c.Bind().JSON(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	rv := &taskmodel.Review{Verdict: in.Verdict, Summary: in.Summary, Checked: in.Checked, NotChecked: in.NotChecked}
	for _, p := range in.Points {
		rv.Points = append(rv.Points, taskmodel.ReviewPoint{Severity: p.Severity, Where: p.Where, What: p.What, Likelihood: p.Likelihood, CoveredBy: p.CoveredBy, Harm: p.Harm})
	}
	if in.Rated {
		if err := rv.RequireLikelihood(); err != nil {
			return errx.Validation(err.Error())
		}
	}
	if err := h.runs.Review(c.Context(), FromContext(c.Context()), c.Params("id"), rv); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
