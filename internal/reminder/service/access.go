package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// ListByTask lists a task's reminders (task lookup enforces access), without
// the messages to other members' sessions and the ones the system plans.
func (s *Service) ListByTask(ctx context.Context, taskID string) ([]*model.Reminder, error) {
	t, err := s.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return s.seen(ctx, t.ID)
}

// seen returns the task's reminders that the caller may see.
func (s *Service) seen(ctx context.Context, taskID bson.ObjectID) ([]*model.Reminder, error) {
	all, err := s.storage.FindByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	me := actor.OwnerOr(ctx, tenant.Get(ctx))
	return slices.DeleteFunc(all, func(r *model.Reminder) bool { return r.Channel == model.ChannelWake || !r.SeenBy(me) }), nil
}

// load finds a reminder the caller may see and change.
func (s *Service) load(ctx context.Context, id string) (*model.Reminder, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, reminder.ErrReminderNotFound
	}
	r, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if r.Channel == model.ChannelWake || !r.SeenBy(actor.OwnerOr(ctx, tenant.Get(ctx))) {
		return nil, reminder.ErrReminderNotFound
	}
	// A reminder follows its task: an area-limited token gets "not found"
	// for reminders of tasks outside its areas (the task lookup is scoped).
	if err := areascope.CheckVia(ctx, func() error {
		_, err := s.tasks.GetByID(ctx, r.TaskID.Hex())
		return err
	}); err != nil {
		return nil, reminder.ErrReminderNotFound
	}
	return r, nil
}
