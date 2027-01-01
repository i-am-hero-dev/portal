package service

import (
	"context"
	"slices"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/logctx"
)

// Rollback takes the "deployed to env" mark off every task that has one of the
// commits: its latest work is not there any more. Nothing is marked deployed,
// the older release has marked its own tasks when it shipped.
func (s *Service) Rollback(ctx context.Context, in delivery.Rollback) (*delivery.DeployResult, error) {
	in.Env = strings.ToLower(strings.TrimSpace(in.Env))
	if !envRe.MatchString(in.Env) {
		return nil, errx.Validation("env must be 1-32 characters: a-z, 0-9, - or _ (e.g. production)")
	}
	if n := len(in.Commits); n == 0 || n > delivery.MaxDeployCommits || !allFull(in.Commits) {
		return nil, errx.Validation("rolled_back must be 1-500 full 40-character commit shas")
	}
	set := shaSet(in.Commits)
	out := &delivery.DeployResult{Tasks: []string{}, RolledBack: []string{}}
	sc := areascope.From(ctx)
	at, dropped := s.now(), true // markers count in the order they came
	drop := func(d *model.Delivery) error {
		if sc != nil && !slices.Contains(sc.ProjectIDs, d.ProjectID) {
			return nil // as in Deploy
		}
		had := false
		now, _, err := delivery.Change(ctx, s.cfg.Storage, d, func(d *model.Delivery) bool {
			if had = d.DropDeploy(in.Env, set, at); had {
				d.UpdatedAt = s.now()
			}
			return true // saved in any case, see below
		})
		if err != nil || !had {
			return err
		}
		dropped = true
		if !slices.Contains(out.RolledBack, d.TaskKey) {
			out.RolledBack = append(out.RolledBack, d.TaskKey)
		}
		s.announceDeploy(ctx, now)
		s.check(ctx, in.Env, now, out) // a deploy came during the rollback, and it is live since that one
		return nil
	}
	// A task whose work came with the pull request of another one copies the release from
	// that one's record, and a third one may copy it from there. So this goes on until no
	// record had a release. That last time saved each of them, so a copy that was read before
	// is refused by the version of its record. A copy keeps its time, so it is dropped as well.
	for dropped {
		dropped = false
		if err := s.eachLanded(ctx, in.Commits, drop); err != nil {
			return nil, err
		}
	}
	logctx.L(ctx, s.cfg.Logger).Info("delivery: rollback", zap.String("env", in.Env),
		zap.Int("commits", len(in.Commits)), zap.Strings("tasks", out.RolledBack))
	return out, nil
}

func allFull(shas []string) bool {
	return !slices.ContainsFunc(shas, func(x string) bool { return !gitsha.Full(x) })
}
