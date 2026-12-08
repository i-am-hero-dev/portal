package service

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

// CheckRun hands a completed check run to the tasks that have the run's
// commit (HERO-144). A task has the commit when a push or PR recorded it in
// its delivery record; a run on a commit nobody recorded is dropped (GitHub
// reports it before the push event only in rare orderings, and the next run
// of the same check fixes it). Without a CIRecorder it does nothing.
func (s *Service) CheckRun(ctx context.Context, run delivery.CheckRun) error { //nolint:gocritic // the Sink interface passes the run by value; AppID (HERO-263) tipped it over the size limit
	if s.cfg.CI == nil && s.autoMerge == nil {
		return nil
	}
	targets, err := s.targets(ctx, run.Installation, run.Repo)
	if err != nil {
		return err
	}
	for i := range targets {
		t := &targets[i]
		recs, err := s.cfg.Storage.WithCommits(t.ctx, []string{run.SHA})
		if err != nil {
			return fmt.Errorf("find commit %s: %w", run.SHA, err)
		}
		var keys []string
		for j := range recs {
			d := &recs[j]
			// Several projects of a tenant can list the repo: each route
			// handles its own project's tasks only. The commit must be this
			// repo's, not a same-sha commit recorded for another repo.
			if d.ProjectID != t.route.ProjectID || !hasRepoCommit(d, run.Repo, run.SHA) {
				continue
			}
			if s.cfg.CI != nil && s.trustedEvidence(d, &run) {
				if err = s.cfg.CI.RecordCheckRun(t.ctx, d.TaskID, run); err != nil {
					return fmt.Errorf("record check run on %s: %w", d.TaskKey, err)
				}
			}
			keys = append(keys, d.TaskKey)
			s.triggerAutoMerge(t, d, run)
		}
		s.cfg.Logger.Info("delivery: check run", zap.String("repo", run.Repo), zap.String("check", run.Name),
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
		if pr.State != model.PROpen || !strings.EqualFold(pr.Repo, run.Repo) || pr.Branch != "hero/"+d.TaskKey {
			continue
		}
		req := delivery.AutoMergeRequest{
			TenantID: t.route.TenantID, ProjectID: d.ProjectID, TaskID: d.TaskID, TaskKey: d.TaskKey,
			Repo: strings.ToLower(run.Repo), PR: pr.Number, SHA: run.SHA,
		}
		if err := s.autoMerge.Trigger(t.ctx, req); err != nil {
			s.cfg.Logger.Warn("delivery: auto-merge trigger failed", zap.String("task", d.TaskKey), zap.Int("pr", pr.Number), zap.Error(err))
		}
	}
}
