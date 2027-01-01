package service

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/logctx"
)

var (
	envRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Deploy marks every task whose commits are in the release as deployed to
// env. Only commits on the default branch count: one that a branch got from
// elsewhere says nothing about the task. The deploy script sends the full shas since the previous release
// (git rev-list prev..HEAD), so the server needs no git access. A production
// check that does not start is no failure of the marker: the result names its task,
// and the same marker again starts it.
func (s *Service) Deploy(ctx context.Context, in delivery.Deploy) (*delivery.DeployResult, error) {
	in.Env = strings.ToLower(strings.TrimSpace(in.Env))
	if !envRe.MatchString(in.Env) {
		return nil, errx.Validation("env must be 1-32 characters: a-z, 0-9, - or _ (e.g. production)")
	}
	if !gitsha.Full(in.SHA) {
		return nil, errx.Validation("sha must be a full 40-character commit sha")
	}
	shas := append([]string{in.SHA}, in.Commits...)
	if len(shas) > delivery.MaxDeployCommits {
		shas = shas[:delivery.MaxDeployCommits] // rev-list is newest first
	}
	for _, x := range shas {
		if !gitsha.Full(x) {
			return nil, errx.Validation("commits must be full 40-character commit shas")
		}
	}
	set := shaSet(shas)
	at, out := s.now(), &delivery.DeployResult{Tasks: []string{}} // markers count in the order they came
	sc := areascope.From(ctx)
	err := s.eachLanded(ctx, shas, func(d *model.Delivery) error {
		// An area-limited token neither marks nor learns about tasks of
		// projects outside its areas (HERO-264).
		if sc != nil && !slices.Contains(sc.ProjectIDs, d.ProjectID) {
			return nil
		}
		out.Tasks = append(out.Tasks, d.TaskKey)
		changed := false // not when this release has marked it already
		now, _, err := delivery.Change(ctx, s.cfg.Storage, d, func(d *model.Delivery) bool {
			if changed = d.SetDeploy(model.Deploy{Env: in.Env, SHA: in.SHA, At: at}, set); changed {
				d.UpdatedAt = s.now()
			}
			return true
		})
		if err != nil {
			return err
		}
		if changed {
			s.announceDeploy(ctx, now)
		}
		s.lookLive(ctx, in.Env, now)
		s.check(ctx, in.Env, now, out) // also of a repeated marker: the first may have failed here
		return nil
	})
	if err != nil {
		return nil, err
	}
	logctx.L(ctx, s.cfg.Logger).Info("delivery: deploy", zap.String("env", in.Env), zap.String("sha", in.SHA),
		zap.Int("commits", len(shas)), zap.Strings("tasks", out.Tasks))
	return out, nil
}

// lookLive has a task that waits for no other deploy after a marker looked at: the looks that
// followed the merge may be over. A look that does not start is no failure of the marker,
// the daily one finds the task.
func (s *Service) lookLive(ctx context.Context, env string, d *model.Delivery) {
	if s.mergeLooks == nil || env != model.EnvProduction {
		return
	}
	settled, err := delivery.Settled(ctx, s.cfg.Storage, d)
	if err == nil && settled {
		err = s.mergeLooks.Look(ctx, d.TaskID)
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: nobody looks at a task that went live", zap.String("task", d.TaskKey), zap.Error(err))
	}
}

// check starts the production checks of a task whose merges are all live after a marker.
func (s *Service) check(ctx context.Context, env string, d *model.Delivery, out *delivery.DeployResult) {
	if s.wentLive == nil || env != model.EnvProduction {
		return
	}
	deployed, err := s.cfg.Storage.DeployedRepos(ctx, d.ProjectID, d.NotLiveRepos())
	if err != nil {
		out.Unchecked = append(out.Unchecked, d.TaskKey)
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: the deployed repos are not known", zap.String("task", d.TaskKey), zap.Error(err))
		return
	}
	d.SetDeployed(deployed) // the checks count from the same merges as the closing
	since, live := d.MergesLive()
	if !live {
		return
	}
	if err := s.wentLive(ctx, d.TaskID, since); err != nil {
		out.Unchecked = append(out.Unchecked, d.TaskKey)
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: production checks not started", zap.String("task", d.TaskKey), zap.Error(err))
	}
}

// eachLanded calls fn once for each record that has one of the commits on the default
// branch: one that is only on a branch does not make the task released. It asks again until
// there is no new one: a task whose work came with the pull request of another task may
// get the commit from that one's record just before fn changes it.
func (s *Service) eachLanded(ctx context.Context, shas []string, fn func(*model.Delivery) error) error {
	set, seen := shaSet(shas), map[bson.ObjectID]bool{}
	for more := true; more; {
		recs, err := s.cfg.Storage.WithCommits(ctx, shas)
		if err != nil {
			return err
		}
		more = false
		for i := range recs {
			if d := &recs[i]; !seen[d.TaskID] && d.LandedIn(set) {
				seen[d.TaskID], more = true, true
				if err = fn(d); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func shaSet(shas []string) map[string]bool {
	set := make(map[string]bool, len(shas))
	for _, x := range shas {
		set[x] = true
	}
	return set
}
