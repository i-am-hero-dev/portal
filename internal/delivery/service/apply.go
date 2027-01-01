package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

// Push records the commits of a push. A commit counts for a task when its
// message names the task, or when the branch name does (every commit of
// "feature/HERO-99-x" is HERO-99 work). A commit that was pushed before counts
// by its message alone: merging main into the branch brings the work of others.
// A push to the default branch marks the commits merged, also those that a task
// has from its branch.
func (s *Service) Push(ctx context.Context, p *delivery.Push) error {
	branch := branchName(p.Ref)
	if branch == "" || p.Deleted {
		return nil
	}
	targets, err := s.targets(ctx, p.Installation, p.Repo)
	if err != nil {
		return err
	}
	onDefault := branch == p.DefaultBranch
	fresh := !onDefault && p.Before == "" && !p.Forced && !slices.ContainsFunc(p.Commits, func(c delivery.PushCommit) bool { return c.Known })
	for i := range targets {
		t := &targets[i]
		byKey := map[string][]model.Commit{}
		var order []string
		add := func(k string, c model.Commit) {
			had := byKey[k]
			if had == nil {
				order = append(order, k)
			}
			if !onDefault {
				if c.Prev = p.Before; p.Forced {
					c.Prev = "" // the push took the old head away
				}
				if len(had) > 0 {
					c.Prev = had[len(had)-1].SHA
				}
				c.Start = fresh && c.SHA == p.Commits[0].SHA
			}
			byKey[k] = append(had, c)
		}
		branchKeys := taskkey.Find(branch, t.route.ProjectKey)
		for _, pc := range p.Commits {
			keys, err := s.messageKeys(t, p.Repo, onDefault, &pc)
			if err != nil {
				return err
			}
			c := model.Commit{Repo: p.Repo, SHA: pc.SHA, Title: firstLine(pc.Message), URL: pc.URL, OnDefault: onDefault, At: pc.At, LandedAt: s.now()}
			ofBranch := branchKeys
			if !onDefault && pc.Known {
				ofBranch = nil
			}
			work := slices.Concat(ofBranch, workOf(pc.Message, t.route.ProjectKey, !onDefault && len(branchKeys) > 0))
			for _, k := range slices.Concat(ofBranch, keys) {
				c.Mention, c.ByMessage = !slices.Contains(work, k), !slices.Contains(ofBranch, k)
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
			var own, landed bson.ObjectID // the task that has a PR of this branch, not merged; the one with commits on the default branch
			err = s.update(t, key, func(d *model.Delivery) (changed bool) {
				own, landed = bson.NilObjectID, bson.NilObjectID
				if onDefault {
					landed = d.TaskID
				}
				for j := range commits {
					changed = d.AddCommit(&commits[j]) || changed
				}
				if !onDefault && slices.Contains(branchKeys, key) {
					if branch != taskkey.Branch(d.TaskKey) {
						return d.SetBranch(model.Branch{Repo: p.Repo, Name: branch, LastSHA: p.After, At: s.now()}) || changed
					}
					changed = d.PushOwn(&model.HeadEvent{Repo: p.Repo, Before: p.Before, Head: p.After, At: s.now()}) || changed
					if len(d.UnmergedIn(p.Repo)) > 0 {
						own = d.TaskID
					}
				}
				return changed
			})
			if err != nil {
				return err
			}
			s.readHeads(t, key, own, p.Repo)
			if ready := readyWork(p, key, t.route.ProjectKey); len(ready) > 0 {
				s.tellPushed(t, key, landed, delivery.PushedWorkOf{Repo: p.Repo, SHAs: ready})
			}
		}
		if onDefault {
			if err = s.land(t, p); err != nil {
				return err
			}
		}
		for _, pc := range p.Commits {
			if !onDefault && len(taskkey.Find(pc.Message, t.route.ProjectKey)) == 0 {
				continue // on a branch only the message can tie a squash of main to another task
			}
			if err = s.untieSquash(t, p.Repo, pc.SHA); err != nil {
				return err
			}
		}
		if onDefault {
			s.baseMoved(t, p)
		}
		logctx.L(ctx, s.cfg.Logger).Info("delivery: push", zap.String("repo", p.Repo), zap.String("branch", branch),
			zap.String("project", t.route.ProjectKey), zap.Strings("tasks", order))
	}
	return nil
}

// land marks the commits of a push to the default branch in the records that
// have them from a branch: their message need not name the task.
func (s *Service) land(t *target, p *delivery.Push) error {
	shas := make([]string, 0, len(p.Commits))
	set := make(map[string]bool, len(p.Commits))
	for i := range p.Commits {
		shas = append(shas, p.Commits[i].SHA)
		set[p.Commits[i].SHA] = true
	}
	for part := range slices.Chunk(shas, delivery.MaxDeployCommits) {
		recs, err := s.cfg.Storage.WithCommits(t.ctx, part)
		if err != nil {
			return err
		}
		for i := range recs {
			if recs[i].ProjectID != t.route.ProjectID {
				continue
			}
			if err = s.change(t.ctx, &recs[i], func(d *model.Delivery) bool { return d.Land(p.Repo, set, s.now()) }); err != nil {
				return err
			}
		}
	}
	return nil
}

// PullRequest records a PR for the tasks whose work it is; a newly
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

// recordPR updates the delivery record of the task whose branch the PR comes from. The
// records of tasks that have a commit in it are left to delivery.PRTasks: the event does
// not tell whether the commit is still there. A key in the title only mentions a task:
// tied by it, that task would wait for this PR.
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
		State: state, Branch: pr.HeadBranch, Fork: pr.Fork, Base: model.BaseOf(pr.BaseBranch, pr.DefaultBranch), HeadSHA: pr.HeadSHA, BaseSHA: pr.BaseSHA, At: s.now(),
	}
	if pr.Merged {
		rec.MergeSHA = pr.MergeSHA // of an open one it is only GitHub's trial merge
	}
	var unasked error // work that could not be asked for: every task gets the merge first
	for i := range targets {
		t := &targets[i]
		var keys []string // the task of the branch, when it is one of this project
		if k, ok := rec.AgentTask(); ok && strings.HasPrefix(k, t.route.ProjectKey+"-") {
			keys = []string{k}
		}
		for _, k := range keys {
			var unread bson.ObjectID // the task whose merged PR has no list of commits yet
			var own bson.ObjectID    // the task that has a PR of this branch, not merged
			var done bson.ObjectID   // the task with a merge, or whose pull requests are all merged
			err = s.update(t, k, func(d *model.Delivery) (changed bool) {
				own, unread, done = bson.NilObjectID, bson.NilObjectID, bson.NilObjectID
				if !pr.Merged {
					changed = d.FollowPR(&rec, &model.HeadEvent{Repo: rec.Repo, Before: pr.Before, Head: rec.HeadSHA, Opened: pr.Action == "opened", At: rec.At})
				} else {
					changed = d.MergePR(&rec)
				}
				if !pr.Fork && pr.HeadBranch == taskkey.Branch(d.TaskKey) && len(d.UnmergedIn(rec.Repo)) > 0 {
					own = d.TaskID
				}
				if pr.Merged && len(d.FindPR(rec.Repo, rec.Number).Commits) == 0 {
					unread = d.TaskID
				}
				if _, all := d.AllMerged(); pr.Merged || all && state != model.PROpen { // a merge may end a question while another one is open
					done = d.TaskID
				}
				return changed
			})
			if err != nil {
				return err
			}
			s.readHeads(t, k, own, rec.Repo)
			s.lookAtLabels(t.ctx, pr.Action, own)
			if pr.Action == "opened" { // its head is no push that anybody is told of
				s.tellPushed(t, k, own, delivery.PushedWorkOf{Repo: rec.Repo, PR: rec.Number})
			}
			if s.mergedCommits != nil && !unread.IsZero() {
				unasked = errors.Join(unasked, s.mergedCommits.Read(t.ctx, unread, rec.Repo, rec.Number))
			}
			if s.mergeLooks != nil && !done.IsZero() {
				unasked = errors.Join(unasked, s.mergeLooks.Look(t.ctx, done))
			}
		}
		if pr.Merged && len(keys) > 0 {
			if err = s.untieSquash(t, rec.Repo, rec.MergeSHA); err != nil {
				return err
			}
		}
		if state != model.PROpen && !pr.Fork {
			unasked = errors.Join(unasked, s.settleCopies(t, &rec))
		}
		if s.prTasks != nil && !pr.Fork {
			unasked = errors.Join(unasked, s.readTasks(t.ctx, pr.Action, t.route.ProjectID, t.route.ProjectKey, &rec))
		}
		logctx.L(ctx, s.cfg.Logger).Info("delivery: pull request", zap.String("repo", pr.Repo), zap.Int("number", pr.Number),
			zap.String("state", state), zap.String("project", t.route.ProjectKey), zap.Strings("tasks", keys))
	}
	return unasked
}
