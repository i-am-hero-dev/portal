package service

import (
	"context"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// MayClose refuses to close a task against the closing rule, with every reason.
func (s *Service) MayClose(ctx context.Context, t *taskmodel.Task) error {
	f, err := s.closeFacts(ctx, t)
	if err != nil {
		return err
	}
	return notYet(f, release.NotClosable(f))
}

// MayCloseUnread is MayClose for iamhero itself, which reads no answers: see release.Unread.
func (s *Service) MayCloseUnread(ctx context.Context, t *taskmodel.Task) error {
	f, err := s.closeFacts(ctx, t)
	if err != nil {
		return err
	}
	return notYet(f, append(release.NotClosable(f), release.Unread(f)...))
}

func notYet(f *release.CloseFacts, why []string) error {
	if len(why) == 0 {
		return nil
	}
	err := errx.Conflict(f.Task.Key + " cannot be closed yet: " + strings.Join(why, "; "))
	if release.OnlyDeployMissing(f, why) {
		return err.Wrap(release.ErrWaitsForDeploy)
	}
	return err
}

func (s *Service) closeFacts(ctx context.Context, t *taskmodel.Task) (*release.CloseFacts, error) {
	f := &release.CloseFacts{Task: t}
	var err error
	if f.Delivery, err = s.cfg.Deliveries.Find(ctx, t.ID); err != nil && !errors.Is(err, delivery.ErrNotFound) {
		return nil, err
	}
	if f.HandOver, err = s.cfg.Verdicts.LastHandOver(ctx, t.ID); err != nil {
		return nil, err
	}
	found, err := s.cfg.Verdicts.Verdicts(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return nil, err
	}
	for _, c := range found {
		f.Verdicts = append(f.Verdicts, release.VerdictOf(t.Key, c))
	}
	if err = s.dropStaleReports(ctx, t.ID, f); err != nil {
		return nil, err
	}
	if f.AsksElsewhere() {
		if f.HandOvers, err = s.cfg.Verdicts.HandedOver(ctx, []bson.ObjectID{t.ID}); err != nil {
			return nil, err
		}
		if f.Repos, err = s.cfg.Repos(ctx, t.ProjectID); err != nil {
			return nil, err
		}
	}
	if f.AsksLine() {
		if f.Line, err = s.cfg.Lines.Get(ctx, t.ProjectID); err != nil && !errors.Is(err, release.ErrNotFound) {
			return nil, err
		}
	}
	if err = s.addCovering(ctx, t.ID, t.Key, found, f); err != nil {
		return nil, err
	}
	if f.AsksCheckTask() {
		checks, err := s.cfg.Tasks.FindChecks(ctx, t.ID, task.MaxClosedChecks)
		if err != nil {
			return nil, err
		}
		for _, c := range checks {
			if c.Status == taskmodel.StatusDone || c.CanBeHeld() {
				f.Checked = append(f.Checked, c.CheckedScenarios(t.ID)...)
			}
		}
	}
	if f.Delivery != nil {
		if f.Deployed, err = s.cfg.Deliveries.DeployedRepos(ctx, f.Delivery.ProjectID, f.Delivery.NotLiveRepos()); err != nil {
			return nil, err
		}
		f.Delivery.SetDeployed(f.Deployed) // the checks count from the same merges as the closing
	}
	return f, nil
}
