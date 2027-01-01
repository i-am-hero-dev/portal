package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	taskdomain "iamhero.dev/internal/task"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// update loads (or starts) the record of the project's task key, applies
// fn and saves it when fn changed something. A key with no such task (typo, other project) is skipped;
// any other lookup error is returned, so the webhook answers 500 and GitHub
// redelivers the event instead of it being lost.
func (s *Service) update(t *target, key string, fn func(*model.Delivery) bool) error {
	task, err := s.cfg.Tasks.FindByKey(t.ctx, key)
	if errors.Is(err, taskdomain.ErrTaskNotFound) {
		logctx.L(t.ctx, s.cfg.Logger).Debug("delivery: task key not found", zap.String("key", key))
		return nil
	}
	if err != nil {
		return fmt.Errorf("find task %s: %w", key, err)
	}
	if task.ProjectID != t.route.ProjectID {
		return nil // the key belongs to another project of the tenant
	}
	of := &model.Delivery{TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID}
	return s.change(t.ctx, of, fn)
}

// change is delivery.Change that also sets the time and announces the record.
func (s *Service) change(ctx context.Context, of *model.Delivery, fn func(*model.Delivery) bool) error {
	d, saved, err := delivery.Change(ctx, s.cfg.Storage, of, s.timed(fn))
	if err != nil {
		return err
	}
	if saved {
		s.announce(ctx, d)
	}
	return nil
}

// timed sets the time of a record that fn changed.
func (s *Service) timed(fn func(*model.Delivery) bool) func(*model.Delivery) bool {
	return func(d *model.Delivery) bool {
		if !fn(d) {
			return false
		}
		d.UpdatedAt = s.now()
		return true
	}
}

// announce tells the live stream that the record of d's task changed. A
// failed publish is only logged: the record is saved, and a page that missed
// the push catches up on its next refresh.
func (s *Service) announce(ctx context.Context, d *model.Delivery) {
	s.announceAs(ctx, d, map[string]string{"taskID": d.TaskID.Hex()})
}

// announceDeploy also says that what is live of the task's work changed (a
// deploy or a rollback). A task may be on hold for that, so lists follow it;
// they do not follow every check of a PR.
func (s *Service) announceDeploy(ctx context.Context, d *model.Delivery) {
	s.announceAs(ctx, d, map[string]string{"taskID": d.TaskID.Hex(), "deployed": "true"})
}

func (s *Service) announceAs(ctx context.Context, d *model.Delivery, payload map[string]string) {
	if s.cfg.Publisher == nil {
		return
	}
	tenantID := tenant.Get(ctx)
	evt, err := evmodel.NewEvent(live.DeliveryChangedTopic, tenantID, "delivery-service", payload)
	if err == nil {
		err = s.cfg.Publisher.Publish(ctx, evt)
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: could not announce a change", zap.String("task", d.TaskKey), zap.Error(err))
	}
}
