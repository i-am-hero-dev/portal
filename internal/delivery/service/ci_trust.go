package service

import (
	"slices"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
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
func (s *Service) trustedEvidence(d *model.Delivery, run *delivery.CheckRun) bool {
	if !s.appAllowed(run.AppID) {
		s.cfg.Logger.Warn("delivery: check run from an app that is not allowed as evidence",
			zap.String("task", d.TaskKey), zap.String("check", run.Name), zap.Int64("app", run.AppID))
		return false
	}
	if !isBranchHeadOrDefault(d, run.Repo, run.SHA) {
		s.cfg.Logger.Info("delivery: check run is not of a branch head or default-branch commit of the task, not evidence",
			zap.String("task", d.TaskKey), zap.String("check", run.Name), zap.String("sha", run.SHA))
		return false
	}
	return true
}

// appAllowed: the owner's list, else GitHub Actions. An unknown app (0)
// never passes.
func (s *Service) appAllowed(id int64) bool {
	if id == 0 {
		return false
	}
	if len(s.cfg.CIApps) == 0 {
		return id == GitHubActionsAppID
	}
	return slices.Contains(s.cfg.CIApps, id)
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
