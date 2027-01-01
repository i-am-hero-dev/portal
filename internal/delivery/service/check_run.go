package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
)

// CheckRun hands a completed check run to the tasks that have the run's
// commit (HERO-144). A task has the commit when a push or PR recorded it in
// its delivery record, or when it is the head of the task's open pull request
// (hasOpenHead). A run on a commit nobody recorded is dropped (GitHub reports
// it before the push event only in rare orderings, and the next run of the
// same check fixes it). Without a CIRecorder it does nothing.
func (s *Service) CheckRun(ctx context.Context, run delivery.CheckRun) error { //nolint:gocritic // the Sink interface passes the run by value; AppID (HERO-263) tipped it over the size limit
	if s.cfg.CI == nil && s.autoMerge == nil && s.checkLog == nil && s.ciResults == nil {
		return nil
	}
	targets, err := s.targets(ctx, run.Installation, run.Repo)
	if err != nil {
		return err
	}
	for i := range targets {
		t := &targets[i]
		if s.checkLog != nil && s.appAllowed(run.AppID) {
			// GitHub does not send the event again, so the rest goes on.
			if err = s.checkLog.CheckFinished(t.ctx, t.route.ProjectID, &run); err != nil {
				logctx.L(ctx, s.cfg.Logger).Warn("delivery: check run not kept", zap.String("check", run.Name), zap.String("project", t.route.ProjectKey), zap.Error(err))
			}
		}
		recs, err := s.cfg.Storage.WithHead(t.ctx, run.SHA)
		if err != nil {
			return fmt.Errorf("find commit %s: %w", run.SHA, err)
		}
		var keys []string
		for j := range recs {
			d := &recs[j]
			// Several projects of a tenant can list the repo: each route
			// handles its own project's tasks only. The commit must be this
			// repo's, not a same-sha commit recorded for another repo.
			if d.ProjectID != t.route.ProjectID || !hasRepoCommit(d, run.Repo, run.SHA) && !hasOpenHead(d, run.Repo, run.SHA) {
				continue
			}
			if s.cfg.CI != nil && s.trustedEvidence(t.ctx, d, &run) {
				if err = s.cfg.CI.RecordCheckRun(t.ctx, d.TaskID, run); err != nil {
					return fmt.Errorf("record check run on %s: %w", d.TaskKey, err)
				}
			}
			if s.appAllowed(run.AppID) {
				if err = s.keepCheck(t.ctx, d, &run); err != nil { // only for people to read: the merge asks GitHub
					logctx.L(ctx, s.cfg.Logger).Warn("delivery: check run not kept with its pull request", zap.String("check", run.Name), zap.String("task", d.TaskKey), zap.Error(err))
				}
			}
			s.readResult(t.ctx, d, &run)
			keys = append(keys, d.TaskKey)
			s.triggerAutoMerge(t, d, run)
		}
		logctx.L(ctx, s.cfg.Logger).Info("delivery: check run", zap.String("repo", run.Repo), zap.String("check", run.Name),
			zap.String("conclusion", run.Conclusion), zap.String("project", t.route.ProjectKey), zap.Strings("tasks", keys))
	}
	return nil
}

// hasRepoCommit reports whether the record holds sha as a commit of repo.
func hasRepoCommit(d *model.Delivery, repo, sha string) bool {
	for i := range d.Commits {
		if d.Commits[i].SHA == sha && strings.EqualFold(d.Commits[i].Repo, repo) {
			return true
		}
	}
	return false
}

// hasOpenHead reports whether sha is the head of an open pull request from a
// branch of the task in repo. The record has no such commit when it was pushed to
// another branch first. Both are needed: a pull request alone may come from a
// fork, and the head of a new branch may be a commit of main.
func hasOpenHead(d *model.Delivery, repo, sha string) bool {
	return slices.ContainsFunc(d.PRs, func(p model.PR) bool {
		return p.State == model.PROpen && p.HeadSHA == sha && strings.EqualFold(p.Repo, repo) &&
			slices.ContainsFunc(d.Branches, func(b model.Branch) bool {
				return b.Name == p.Branch && b.LastSHA == sha && strings.EqualFold(b.Repo, repo)
			})
	})
}

// keepCheck notes how the check ended with the open pull request whose head it
// ran at, for whoever wants to know why that one waits.
func (s *Service) keepCheck(ctx context.Context, d *model.Delivery, run *delivery.CheckRun) error {
	return s.change(ctx, d, func(d *model.Delivery) bool {
		return d.CheckEnded(run.Repo, run.SHA, model.PRCheck{Name: run.Name, Conclusion: run.Conclusion, URL: run.URL, At: run.At})
	})
}

// triggerAutoMerge hints the auto-merge flow when the commit is the head of
// an open agent PR of the task: the PR's branch is hero/<KEY>, the name the
// runner pushes (HERO-170). Anything else (a hand-made PR, another branch)
// never starts the flow. A failure to start is only logged: the check run is
// already recorded, and the next completed check of the commit retries.
func (s *Service) triggerAutoMerge(t *target, d *model.Delivery, run delivery.CheckRun) { //nolint:gocritic // same run value as CheckRun
	if s.autoMerge == nil {
		return
	}
	for i := range d.PRs {
		pr := &d.PRs[i]
		if pr.State != model.PROpen || !strings.EqualFold(pr.Repo, run.Repo) || pr.Branch != taskkey.Branch(d.TaskKey) {
			continue
		}
		req := delivery.AutoMergeRequest{
			TenantID: t.route.TenantID, ProjectID: d.ProjectID, TaskID: d.TaskID, TaskKey: d.TaskKey,
			Repo: strings.ToLower(run.Repo), PR: pr.Number, SHA: run.SHA,
		}
		if err := s.autoMerge.Trigger(t.ctx, req); err != nil {
			logctx.L(t.ctx, s.cfg.Logger).Warn("delivery: auto-merge trigger failed", zap.String("task", d.TaskKey), zap.Int("pr", pr.Number), zap.Error(err))
		}
	}
}
