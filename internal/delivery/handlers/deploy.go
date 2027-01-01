// Package handlers exposes the deploy marker (HERO-100): a deploy script
// tells iamhero which commits went live, and tasks holding them are marked
// deployed to that environment.
package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/errx"
)

// Deployer records a release.
type Deployer interface {
	Deploy(ctx context.Context, in delivery.Deploy) (*delivery.DeployResult, error)
	Rollback(ctx context.Context, in delivery.Rollback) (*delivery.DeployResult, error)
}

// Releases learns what is on production now.
type Releases interface {
	// Deployed returns how many projects release the repo, or
	// release.ErrNotRunning for a commit this server can see is not live.
	Deployed(ctx context.Context, repo, sha string) (int, error)
	// RolledBack is Deployed for an older commit than the one before. held is in
	// how many of the projects the first lost commit is on hold now.
	RolledBack(ctx context.Context, in *release.Rollback) (projects, held int, err error)
}

// Handler serves POST /api/v1/deploys.
type Handler struct {
	svc      Deployer
	releases Releases // optional
	skipped  Skipped  // optional
	after    func(ctx context.Context)
}

// Skipped says why a deploy of repo is not the production of projects that have
// the repo, one line per project. It has no error to return: production is stored
// by then, and a marker of a rollback has tasks to change after it.
type Skipped func(ctx context.Context, repo string) []string

// New creates the handler.
func New(svc Deployer) *Handler { return &Handler{svc: svc} }

// WithReleases also hands production releases to r.
func (h *Handler) WithReleases(r Releases) *Handler {
	h.releases = r
	return h
}

// WithSkipped adds the reasons of f to the answer of a production marker.
func (h *Handler) WithSkipped(f Skipped) *Handler {
	h.skipped = f
	return h
}

// WithAfterProduction calls f after a marker about production was stored, before it is
// answered; nil is off.
func (h *Handler) WithAfterProduction(f func(ctx context.Context)) *Handler {
	h.after = f
	return h
}

// stored tells who waits for a change of production that there was one.
func (h *Handler) stored(ctx context.Context, env string) {
	if h.after != nil && isProduction(env) {
		h.after(ctx)
	}
}

func isProduction(env string) bool {
	return strings.EqualFold(strings.TrimSpace(env), model.EnvProduction)
}

// RegisterRoutes registers on the protected group (Bearer api token).
func (h *Handler) RegisterRoutes(r fiber.Router) { r.Post("/api/v1/deploys", h.deploy) }

// DeployRequest is the body the deploy script sends.
type DeployRequest struct {
	Env string `json:"env"`
	// Repo is the owner/name the commits are of; older scripts do not send it.
	Repo    string   `json:"repo"`
	SHA     string   `json:"sha"`
	Commits []string `json:"commits"`
	// RolledBack makes it the marker of a rollback: the server went back to sha
	// and lost these commits. The last one is the first that has to ship again.
	RolledBack []string `json:"rolled_back"`
	// RollbackID is the same when the marker of one rollback is sent again: a
	// hold that somebody cleared does not come back then.
	RollbackID string `json:"rollback_id"`
}

// DeployResponse is the answer.
type DeployResponse struct {
	*delivery.DeployResult
	// Projects is how many projects now have this commit as their production;
	// absent when the marker was not about a repo's production.
	Projects *int `json:"release_projects,omitempty"`
	// Skipped says which projects have the repo but did not take the commit, and why.
	Skipped []string `json:"release_skipped,omitempty"`
	// Refused says why the marker did not change what is known to be on
	// production, though its tasks were marked.
	Refused string `json:"release_refused,omitempty"`
	// Held: in how many projects the first commit that a rollback lost is on hold
	// now; absent when the marker was not about a rollback of production.
	Held *int `json:"release_held,omitempty"`
}

func (h *Handler) deploy(c fiber.Ctx) error {
	var req DeployRequest
	if err := c.Bind().JSON(&req); err != nil {
		return errx.Validation("body must be JSON: {env, repo, sha, commits}")
	}
	if len(req.RolledBack) > 0 {
		return h.rollback(c, &req)
	}
	res, err := h.svc.Deploy(c.Context(), delivery.Deploy{Env: req.Env, SHA: req.SHA, Commits: req.Commits})
	if err != nil {
		return err
	}
	out := DeployResponse{DeployResult: res}
	if err = h.production(c.Context(), &req, &out); err != nil && !errors.Is(err, release.ErrNotRunning) {
		return err
	}
	h.stored(c.Context(), req.Env)
	return c.JSON(out)
}

// rollback asks the releases first: a marker that comes late, when a newer
// commit runs again, must not change the tasks.
func (h *Handler) rollback(c fiber.Ctx, req *DeployRequest) error {
	if len(req.Commits) > 0 {
		return errx.Validation("a marker has commits (they went live) or rolled_back (they are not live any more), not both")
	}
	out := DeployResponse{DeployResult: &delivery.DeployResult{Tasks: []string{}, RolledBack: []string{}}}
	err := h.production(c.Context(), req, &out)
	if errors.Is(err, release.ErrNotRunning) {
		return c.JSON(out)
	}
	if err != nil {
		return err
	}
	if out.DeployResult, err = h.svc.Rollback(c.Context(), delivery.Rollback{Env: req.Env, Commits: req.RolledBack}); err != nil {
		return err
	}
	h.stored(c.Context(), req.Env)
	return c.JSON(out)
}

// production tells the releases what a marker about a repo's production says.
// A refusal goes into out; ErrNotRunning is returned too.
func (h *Handler) production(ctx context.Context, req *DeployRequest, out *DeployResponse) error {
	if h.releases == nil || req.Repo == "" || !isProduction(req.Env) {
		return nil
	}
	if !tokenhandlers.HasScope(ctx, tokenmodel.ScopeReleasesWrite) {
		out.Refused = "the token lacks the releases:write scope"
		return nil
	}
	var n int
	var err error
	if len(req.RolledBack) > 0 {
		var held int
		n, held, err = h.releases.RolledBack(ctx, &release.Rollback{Repo: req.Repo, SHA: req.SHA, Off: req.RolledBack, ID: req.RollbackID})
		if err == nil {
			out.Held = &held
		}
	} else {
		n, err = h.releases.Deployed(ctx, req.Repo, req.SHA)
	}
	if errors.Is(err, release.ErrNotRunning) {
		out.Refused = release.ErrNotRunning.Error()
	}
	if err != nil {
		return err
	}
	out.Projects = &n
	if h.skipped != nil {
		out.Skipped = h.skipped(ctx, req.Repo)
	}
	return nil
}
