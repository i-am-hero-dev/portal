package service

import (
	"context"
	"slices"

	"iamhero.dev/pkg/taskkey"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

// Push records the commits of a push. A commit counts for a task when its
// message names the task, or when the branch name does (every commit of
// "feature/HERO-99-x" is HERO-99 work). A push to the default branch marks
// those commits merged.
func (s *Service) Push(ctx context.Context, p delivery.Push) error {
	branch := branchName(p.Ref)
	if branch == "" || p.Deleted {
		return nil
	}
	targets, err := s.targets(ctx, p.Installation, p.Repo)
	if err != nil {
		return err
	}
	onDefault := branch == p.DefaultBranch
	for i := range targets {
		t := &targets[i]
		byKey := map[string][]model.Commit{}
		var order []string
		add := func(k string, c model.Commit) {
			if _, ok := byKey[k]; !ok {
				order = append(order, k)
			}
			byKey[k] = append(byKey[k], c)
		}
		branchKeys := taskkey.Find(branch, t.route.ProjectKey)
		for _, pc := range p.Commits {
			c := model.Commit{Repo: p.Repo, SHA: pc.SHA, Title: firstLine(pc.Message), URL: pc.URL, OnDefault: onDefault, At: pc.At}
			for _, k := range slices.Concat(branchKeys, taskkey.Find(pc.Message, t.route.ProjectKey)) {
				add(k, c)
			}
		}
		for _, k := range branchKeys {
			if _, ok := byKey[k]; !ok {
				order = append(order, k) // a new branch with no commits yet
				byKey[k] = nil
			}
		}
		for _, k := range order {
			commits, key := byKey[k], k
			err = s.update(t, key, func(d *model.Delivery) {
				for _, c := range commits {
					d.AddCommit(c)
				}
				if !onDefault && slices.Contains(branchKeys, key) {
					d.SetBranch(model.Branch{Repo: p.Repo, Name: branch, LastSHA: p.After, At: s.now()})
				}
			})
			if err != nil {
				return err
			}
		}
		s.cfg.Logger.Info("delivery: push", zap.String("repo", p.Repo), zap.String("branch", branch),
			zap.String("project", t.route.ProjectKey), zap.Strings("tasks", order))
	}
	return nil
}

// PullRequest records a PR whose title or head branch names a task; a newly
// opened PR also goes to the inbox (after the record, so a failed capture
// that makes GitHub redeliver repeats only idempotent record updates).
func (s *Service) PullRequest(ctx context.Context, pr *delivery.PullRequest) error {
	if err := s.recordPR(ctx, pr); err != nil {
		return err
	}
	if pr.Action != "opened" {
		return nil
	}
	return s.toInbox(ctx, inboxItem{
		kind: "PR", installation: pr.Installation, repo: pr.Repo, number: pr.Number,
		title: pr.Title, body: pr.Body, url: pr.URL, author: pr.Author,
	})
}

// recordPR updates the delivery record of every task the PR names.
func (s *Service) recordPR(ctx context.Context, pr *delivery.PullRequest) error {
	targets, err := s.targets(ctx, pr.Installation, pr.Repo)
	if err != nil {
		return err
	}
	state := pr.State
	if pr.Merged {
		state = model.PRMerged
	}
	rec := model.PR{
		Repo: pr.Repo, Number: pr.Number, Title: pr.Title, URL: pr.URL,
		State: state, Branch: pr.HeadBranch, MergeSHA: pr.MergeSHA, At: s.now(),
	}
	for i := range targets {
		t := &targets[i]
		keys := taskkey.Find(pr.Title+" "+pr.HeadBranch, t.route.ProjectKey)
		for _, k := range keys {
			err = s.update(t, k, func(d *model.Delivery) {
				d.SetPR(&rec)
				// The merge commit is what a deploy marker sends; record it so
				// the task is marked live even when the squash title has no key.
				if pr.Merged && pr.MergeSHA != "" {
					d.AddCommit(model.Commit{Repo: pr.Repo, SHA: pr.MergeSHA, Title: pr.Title, URL: pr.URL, OnDefault: true, At: s.now()})
				}
			})
			if err != nil {
				return err
			}
		}
		s.cfg.Logger.Info("delivery: pull request", zap.String("repo", pr.Repo), zap.Int("number", pr.Number),
			zap.String("state", state), zap.String("project", t.route.ProjectKey), zap.Strings("tasks", keys))
	}
	return nil
}
