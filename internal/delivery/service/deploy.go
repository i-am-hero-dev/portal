package service

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

var (
	shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)
	envRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Deploy marks every task whose commits are in the release as deployed to
// env. The deploy script sends the full shas since the previous release
// (git rev-list prev..HEAD), so the server needs no git access.
func (s *Service) Deploy(ctx context.Context, in delivery.Deploy) (*delivery.DeployResult, error) {
	in.Env = strings.ToLower(strings.TrimSpace(in.Env))
	if !envRe.MatchString(in.Env) {
		return nil, errx.Validation("env must be 1-32 characters: a-z, 0-9, - or _ (e.g. production)")
	}
	if !shaRe.MatchString(in.SHA) {
		return nil, errx.Validation("sha must be a full 40-character commit sha")
	}
	shas := append([]string{in.SHA}, in.Commits...)
	if len(shas) > delivery.MaxDeployCommits {
		shas = shas[:delivery.MaxDeployCommits] // rev-list is newest first
	}
	for _, x := range shas {
		if !shaRe.MatchString(x) {
			return nil, errx.Validation("commits must be full 40-character commit shas")
		}
	}
	recs, err := s.cfg.Storage.WithCommits(ctx, shas)
	if err != nil {
		return nil, err
	}
	out := &delivery.DeployResult{Tasks: []string{}}
	sc := areascope.From(ctx)
	for i := range recs {
		d := &recs[i]
		// An area-limited token neither marks nor learns about tasks of
		// projects outside its areas (HERO-264).
		if sc != nil && !slices.Contains(sc.ProjectIDs, d.ProjectID) {
			continue
		}
		out.Tasks = append(out.Tasks, d.TaskKey)
		if !d.SetDeploy(model.Deploy{Env: in.Env, SHA: in.SHA, At: s.now()}) {
			continue // already marked by this release
		}
		d.UpdatedAt = s.now()
		if err = s.cfg.Storage.Save(ctx, d); err != nil {
			return nil, err
		}
	}
	s.cfg.Logger.Info("delivery: deploy", zap.String("env", in.Env), zap.String("sha", in.SHA),
		zap.Int("commits", len(shas)), zap.Strings("tasks", out.Tasks))
	return out, nil
}
