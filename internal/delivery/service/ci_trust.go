package service

import (
	"context"
	"slices"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
)

// GitHubActionsAppID is the id of GitHub's own Actions app: the default
// source of check runs the owner trusts as @ci evidence.
const GitHubActionsAppID int64 = 15368

// trustedEvidence says whether a completed check run may become @ci
// evidence of the task whose delivery record is d (HERO-263). Anyone who can
// push to the repo or hold a token for it can create a check run with any
// name, so the name alone proves nothing. Two things must hold:
//   - the run was made by an allowed GitHub App (the owner's list, default
//     GitHub Actions), so an agent's own app or token cannot vouch for it;
//   - the run is of a commit that is the head of one of the task's branches
//     or already on the default branch, so a run on a commit the task never
//     had (or an old one) is not used.
//
// A refused run is logged and dropped; auto-merge does not use this check
// (it reads GitHub itself).
func (s *Service) trustedEvidence(ctx context.Context, d *model.Delivery, run *delivery.CheckRun) bool {
	if !s.appAllowed(run.AppID) {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: check run from an app that is not allowed as evidence",
			zap.String("task", d.TaskKey), zap.String("check", run.Name), zap.Int64("app", run.AppID))
		return false
	}
	if !isBranchHeadOrDefault(d, run.Repo, run.SHA) {
		logctx.L(ctx, s.cfg.Logger).Info("delivery: check run is not of a branch head or default-branch commit of the task, not evidence",
			zap.String("task", d.TaskKey), zap.String("check", run.Name), zap.String("sha", run.SHA))
		return false
	}
	return true
}

// appAllowed: see TrustedApp.
func (s *Service) appAllowed(id int64) bool { return TrustedApp(s.cfg.CIApps, id) }

// TrustedApp says whether the check runs of a GitHub App count: it is on the owner's list,
// or it is GitHub Actions when the list is empty. An unknown app (0) never passes.
func TrustedApp(list []int64, id int64) bool {
	if id == 0 {
		return false
	}
	if len(list) == 0 {
		return id == GitHubActionsAppID
	}
	return slices.Contains(list, id)
}

// isBranchHeadOrDefault: sha is the last pushed commit of a task branch of
// repo, or a commit of repo that reached the default branch.
func isBranchHeadOrDefault(d *model.Delivery, repo, sha string) bool {
	for i := range d.Branches {
		if b := &d.Branches[i]; b.LastSHA == sha && strings.EqualFold(b.Repo, repo) {
			return true
		}
	}
	for i := range d.Commits {
		if c := &d.Commits[i]; c.OnDefault && c.SHA == sha && strings.EqualFold(c.Repo, repo) {
			return true
		}
	}
	return false
}
